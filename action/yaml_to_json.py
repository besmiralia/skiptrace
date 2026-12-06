#!/usr/bin/env python3
"""Convert a skiptrace YAML file to one JSON document.

The GitHub Action reads store.path and copies policy fields before the
skiptrace binary runs. This is the same subset the CLI accepts: comments,
block and flow mappings and sequences, and plain, single-quoted, and
double-quoted scalars. Anchors, aliases, merge keys, tags, and block
scalars (| and >) are rejected. A value that starts with * has to be quoted.
"""

import json
import re
import sys

_FLOAT = re.compile(r"^[-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?$")
_BOOL = {
    "true": True,
    "True": True,
    "TRUE": True,
    "false": False,
    "False": False,
    "FALSE": False,
}
_NULL = {"", "~", "null", "Null", "NULL"}


class YAMLError(Exception):
    pass


class Line:
    def __init__(self, indent, text, number):
        self.indent = indent
        self.text = text
        self.number = number


def fail(number, message):
    where = f"line {number}: " if number else ""
    raise YAMLError(where + message)


def indent_of(raw, number):
    i = 0
    while i < len(raw) and raw[i] == " ":
        i += 1
    if i < len(raw) and raw[i] == "\t":
        fail(number, "YAML indentation must be spaces")
    return i


def strip_comment(s):
    in_single = False
    in_double = False
    i = 0
    while i < len(s):
        c = s[i]
        if in_single:
            if c == "'":
                if i + 1 < len(s) and s[i + 1] == "'":
                    i += 2
                    continue
                in_single = False
            i += 1
            continue
        if in_double:
            if c == "\\":
                i += 2
                continue
            if c == '"':
                in_double = False
            i += 1
            continue
        if c == "'":
            in_single = True
        elif c == '"':
            in_double = True
        elif c == "#" and (i == 0 or s[i - 1] in " \t"):
            return s[:i].rstrip()
        i += 1
    return s.rstrip()


def structures_closed(s):
    """True when quotes are closed and flow brackets are balanced."""
    in_single = False
    in_double = False
    depth = 0
    i = 0
    while i < len(s):
        c = s[i]
        if in_single:
            if c == "'":
                if i + 1 < len(s) and s[i + 1] == "'":
                    i += 2
                    continue
                in_single = False
            i += 1
            continue
        if in_double:
            if c == "\\":
                if i + 1 >= len(s):
                    return False
                i += 2
                continue
            if c == '"':
                in_double = False
            i += 1
            continue
        if c == "'":
            in_single = True
        elif c == '"':
            in_double = True
        elif c in "[{":
            depth += 1
        elif c in "]}":
            depth -= 1
            if depth < 0:
                return True
        i += 1
    return not in_single and not in_double and depth == 0


def logical_lines(text):
    if text.startswith("\ufeff"):
        text = text[1:]
    raw_lines = text.splitlines()
    out = []
    i = 0
    while i < len(raw_lines):
        number = i + 1
        raw = raw_lines[i].rstrip("\r")
        if raw.strip() == "" or raw.lstrip(" ").startswith("#"):
            i += 1
            continue
        indent = indent_of(raw, number)
        body = strip_comment(raw[indent:])
        while not structures_closed(body):
            i += 1
            if i >= len(raw_lines):
                fail(number, "unclosed quote or bracket")
            body += "\n" + raw_lines[i].rstrip("\r")
        out.append(Line(indent, body, number))
        i += 1
    return out


def split_key(text):
    """Return (key, value) when text is a block mapping entry.

    value is None when the entry is 'key:' with nothing after it.
    Returns None when text is not a key.
    """
    in_single = False
    in_double = False
    depth = 0
    i = 0
    while i < len(text):
        c = text[i]
        if in_single:
            if c == "'":
                if i + 1 < len(text) and text[i + 1] == "'":
                    i += 2
                    continue
                in_single = False
            i += 1
            continue
        if in_double:
            if c == "\\":
                i += 2
                continue
            if c == '"':
                in_double = False
            i += 1
            continue
        if c == "'":
            in_single = True
            i += 1
            continue
        if c == '"':
            in_double = True
            i += 1
            continue
        if c in "[{":
            depth += 1
        elif c in "]}":
            depth = max(0, depth - 1)
        elif c == ":" and depth == 0 and not in_single and not in_double:
            nxt = text[i + 1] if i + 1 < len(text) else ""
            if nxt == "" or nxt in " \t\n":
                key = text[:i].strip()
                rest = text[i + 1 :].strip()
                if key == "":
                    return ("", None)
                return (key, None if rest == "" else rest)
        i += 1
    return None


def after_dash(text, line_indent):
    """Return (content, content_column) for a sequence indicator."""
    if not text.startswith("-"):
        return None
    if text == "-":
        return ("", line_indent + 2)
    if text[1] != " ":
        return None
    rest = text[2:]
    extra = 0
    while extra < len(rest) and rest[extra] == " ":
        extra += 1
    return (rest[extra:], line_indent + 2 + extra)


def parse_document(text):
    lines = logical_lines(text)
    if not lines:
        fail(0, "file is empty")
    if lines[0].text.startswith("%"):
        fail(lines[0].number, "YAML directives are not supported")
    if lines[0].text == "---":
        lines = lines[1:]
        if not lines:
            fail(0, "file is empty")
    if lines[0].text == "..." or lines[0].text.startswith("---"):
        fail(lines[0].number, "multiple YAML documents are not allowed")
    value, index = parse_block(lines, 0, 0)
    if index < len(lines):
        if lines[index].text == "---" or lines[index].text == "...":
            fail(lines[index].number, "multiple YAML documents are not allowed")
        fail(lines[index].number, "extra YAML content")
    if not isinstance(value, dict):
        fail(lines[0].number, "must be a mapping")
    return value


def parse_block(lines, index, min_indent):
    if index >= len(lines) or lines[index].indent < min_indent:
        return None, index
    text = lines[index].text.lstrip()
    if text[:1] in "{[\"'":
        return parse_value(text, lines[index].number), index + 1
    if after_dash(lines[index].text, lines[index].indent) is not None:
        return parse_sequence(lines, index, lines[index].indent)
    return parse_mapping(lines, index, lines[index].indent)


def parse_sequence(lines, index, indent):
    items = []
    while index < len(lines) and lines[index].indent == indent:
        dashed = after_dash(lines[index].text, indent)
        if dashed is None:
            break
        content, col = dashed
        number = lines[index].number
        if content == "":
            item, index = parse_block(lines, index + 1, indent + 1)
            items.append(item)
            continue
        entry = split_key(content)
        if entry is not None and not content.startswith(("{", "[")):
            item, index = parse_mapping_item(lines, index, col, entry)
            items.append(item)
            continue
        items.append(parse_value(content, number))
        index += 1
    if not items:
        fail(lines[index].number if index < len(lines) else 0, "expected a list item")
    return items, index


def parse_mapping(lines, index, indent):
    mapping = {}
    if index >= len(lines) or split_key(lines[index].text) is None:
        fail(lines[index].number if index < len(lines) else 0, "expected a mapping")
    while index < len(lines) and lines[index].indent == indent:
        if after_dash(lines[index].text, indent) is not None:
            break
        entry = split_key(lines[index].text)
        if entry is None:
            break
        key, value_src = entry
        index = assign(mapping, key, value_src, lines, index, indent)
    return mapping, index


def parse_mapping_item(lines, index, key_indent, entry):
    mapping = {}
    key, value_src = entry
    index = assign(mapping, key, value_src, lines, index, key_indent)
    while index < len(lines) and lines[index].indent == key_indent:
        if after_dash(lines[index].text, key_indent) is not None:
            break
        nxt = split_key(lines[index].text)
        if nxt is None:
            break
        key, value_src = nxt
        index = assign(mapping, key, value_src, lines, index, key_indent)
    return mapping, index


def assign(mapping, key, value_src, lines, index, key_indent):
    number = lines[index].number
    if key in mapping:
        fail(number, f"duplicate field {key!r}")
    if key == "<<":
        fail(number, "YAML merge keys are not supported")
    if value_src is None:
        if index + 1 < len(lines) and lines[index + 1].indent > key_indent:
            value, index = parse_block(lines, index + 1, key_indent + 1)
        else:
            value = None
            index += 1
    else:
        value = parse_value(value_src, number)
        index += 1
    check_key(key, number)
    mapping[key] = value
    return index


def check_key(key, number):
    if key == "":
        fail(number, "mapping key is empty")
    if key[0] in "*&!":
        fail(number, 'quote a value that starts with * ("**/target/**")')


def parse_value(text, number):
    text = text.strip()
    if text == "":
        return None
    if text[0] in "|>":
        fail(number, "block scalars are not supported; use a quoted string")
    if text[0] == "*":
        fail(number, 'quote a value that starts with * ("**/target/**")')
    if text[0] == "&":
        fail(number, "YAML anchors are not supported")
    if text[0] == "!":
        fail(number, "YAML tags are not supported")
    if text[0] == "[":
        value, end = parse_flow_sequence(text, 0, number)
        if text[end:].strip():
            fail(number, "extra YAML content after a list")
        return value
    if text[0] == "{":
        value, end = parse_flow_mapping(text, 0, number)
        if text[end:].strip():
            fail(number, "extra YAML content after a mapping")
        return value
    if text[0] == '"':
        value, end = read_double(text, 0, number)
        if text[end:].strip():
            fail(number, "extra YAML content after a string")
        return value
    if text[0] == "'":
        value, end = read_single(text, 0, number)
        if text[end:].strip():
            fail(number, "extra YAML content after a string")
        return value
    return resolve_plain(text, number)


def skip_ws(text, index):
    while index < len(text):
        if text[index] in " \t\r\n":
            index += 1
            continue
        if text[index] == "#" and (index == 0 or text[index - 1] in " \t\r\n"):
            while index < len(text) and text[index] != "\n":
                index += 1
            continue
        break
    return index


def parse_flow_sequence(text, index, number):
    if text[index] != "[":
        fail(number, "expected a list")
    index += 1
    items = []
    while True:
        index = skip_ws(text, index)
        if index >= len(text):
            fail(number, "unclosed list")
        if text[index] == "]":
            return items, index + 1
        if text[index] == ",":
            fail(number, "trailing comma is not allowed")
        value, index = parse_flow_value(text, index, number)
        items.append(value)
        index = skip_ws(text, index)
        if index < len(text) and text[index] == ",":
            index += 1
            continue
        index = skip_ws(text, index)
        if index < len(text) and text[index] == "]":
            return items, index + 1
        fail(number, "expected ',' or ']' in a list")


def parse_flow_mapping(text, index, number):
    if text[index] != "{":
        fail(number, "expected a mapping")
    index += 1
    mapping = {}
    while True:
        index = skip_ws(text, index)
        if index >= len(text):
            fail(number, "unclosed mapping")
        if text[index] == "}":
            return mapping, index + 1
        if text[index] == ",":
            fail(number, "trailing comma is not allowed")
        key, index = parse_flow_key(text, index, number)
        if key in mapping:
            fail(number, f"duplicate field {key!r}")
        index = skip_ws(text, index)
        if index >= len(text) or text[index] != ":":
            fail(number, "expected ':' in a mapping")
        index += 1
        index = skip_ws(text, index)
        if index < len(text) and text[index] in ",}":
            value = None
        else:
            value, index = parse_flow_value(text, index, number)
        mapping[key] = value
        index = skip_ws(text, index)
        if index < len(text) and text[index] == ",":
            index += 1
            continue
        index = skip_ws(text, index)
        if index < len(text) and text[index] == "}":
            return mapping, index + 1
        fail(number, "expected ',' or '}' in a mapping")


def parse_flow_key(text, index, number):
    index = skip_ws(text, index)
    if index >= len(text):
        fail(number, "missing mapping key")
    if text[index] == '"':
        return read_double(text, index, number)
    if text[index] == "'":
        return read_single(text, index, number)
    start = index
    while index < len(text):
        if text[index] == ":" and (index + 1 >= len(text) or text[index + 1] in " \t\n,}]"):
            break
        if text[index] in "\n,{}[]":
            break
        index += 1
    key = text[start:index].strip()
    check_key(key, number)
    return key, index


def parse_flow_value(text, index, number):
    index = skip_ws(text, index)
    if index >= len(text):
        fail(number, "missing value")
    c = text[index]
    if c == "[":
        return parse_flow_sequence(text, index, number)
    if c == "{":
        return parse_flow_mapping(text, index, number)
    if c == '"':
        return read_double(text, index, number)
    if c == "'":
        return read_single(text, index, number)
    if c in "*&!|>":
        parse_value(text[index:], number)
    return read_plain_flow(text, index, number)


def read_plain_flow(text, index, number):
    start = index
    while index < len(text):
        c = text[index]
        if c in ",[]{}":
            break
        if c == "#" and index > start and text[index - 1] in " \t":
            break
        if c == "\n":
            break
        index += 1
    token = text[start:index].strip()
    if token == "":
        fail(number, "missing value")
    return resolve_plain(token, number), index


def read_double(text, index, number):
    if text[index] != '"':
        fail(number, "expected a quoted string")
    index += 1
    out = []
    escapes = {
        "n": "\n",
        "t": "\t",
        "r": "\r",
        "\\": "\\",
        '"': '"',
        "/": "/",
        "0": "\0",
        "b": "\b",
        "f": "\f",
        "a": "\a",
        "v": "\v",
        "e": "\x1b",
    }
    while index < len(text):
        c = text[index]
        if c == '"':
            return "".join(out), index + 1
        if c == "\\":
            if index + 1 >= len(text):
                fail(number, "unclosed string")
            nxt = text[index + 1]
            if nxt in escapes:
                out.append(escapes[nxt])
                index += 2
                continue
            if nxt in "\n\r":
                index += 2
                if nxt == "\r" and index < len(text) and text[index] == "\n":
                    index += 1
                while index < len(text) and text[index] == " ":
                    index += 1
                continue
            if nxt == "x" and index + 3 < len(text):
                out.append(chr(int(text[index + 2 : index + 4], 16)))
                index += 4
                continue
            if nxt == "u" and index + 5 < len(text):
                out.append(chr(int(text[index + 2 : index + 6], 16)))
                index += 6
                continue
            if nxt == "U" and index + 9 < len(text):
                out.append(chr(int(text[index + 2 : index + 10], 16)))
                index += 10
                continue
            fail(number, f"unknown string escape \\{nxt}")
        if c == "\n":
            out.append(" ")
            index += 1
            continue
        if c == "\r":
            index += 1
            continue
        out.append(c)
        index += 1
    fail(number, "unclosed string")


def read_single(text, index, number):
    if text[index] != "'":
        fail(number, "expected a quoted string")
    index += 1
    out = []
    while index < len(text):
        if text[index] == "'":
            if index + 1 < len(text) and text[index + 1] == "'":
                out.append("'")
                index += 2
                continue
            return "".join(out), index + 1
        if text[index] == "\n":
            out.append(" ")
            index += 1
            continue
        if text[index] == "\r":
            index += 1
            continue
        out.append(text[index])
        index += 1
    fail(number, "unclosed string")


def resolve_plain(token, number):
    if token in _NULL:
        return None
    if token in _BOOL:
        return _BOOL[token]
    if token[0] in "*&!|>":
        parse_value(token, number)
    lowered = token.lower()
    if lowered in {".nan", "+.nan", "-.nan", ".inf", "+.inf", "-.inf"}:
        fail(number, "non-finite numbers are not supported")
    integer = parse_int(token)
    if integer is not None:
        return integer
    plain = token.replace("_", "")
    if _FLOAT.match(plain):
        try:
            return float(plain)
        except ValueError:
            pass
    return token


def parse_int(token):
    plain = token.replace("_", "")
    sign = 1
    body = plain
    if body.startswith("+"):
        body = body[1:]
    elif body.startswith("-"):
        sign = -1
        body = body[1:]
    if body == "" or not body[0].isdigit():
        return None
    try:
        if body[:2].lower() in {"0x", "0b", "0o"} and len(body) > 2:
            return sign * int(body, 0)
        if len(body) > 1 and body[0] == "0" and all(c in "01234567" for c in body):
            return sign * int(body, 8)
        if body.isdigit():
            return sign * int(body, 10)
    except ValueError:
        return None
    return None


def main(argv):
    if len(argv) != 2:
        sys.stderr.write("usage: yaml_to_json.py FILE\n")
        return 2
    try:
        with open(argv[1], encoding="utf-8") as fh:
            text = fh.read()
        value = parse_document(text)
    except YAMLError as err:
        sys.stderr.write(f"yaml: {err}\n")
        return 1
    except OSError as err:
        sys.stderr.write(f"yaml: {err}\n")
        return 1
    json.dump(value, sys.stdout, ensure_ascii=False)
    sys.stdout.write("\n")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
