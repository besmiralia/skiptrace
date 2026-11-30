package java

import (
	"path"
	"path/filepath"
	"strings"
)

// Gradle settings are tokenized, not matched with a regex over the raw file.
// Whitespace, // and /* */ comments, and quoted strings are real tokens.
// A triple quote is a Groovy string this parser does not evaluate, so the
// command stays whole. include of only string literals adds projects.
// includeBuild and includeFlat pull in another build, which is not one
// project path, so the command stays whole.

type tokenKind int

const (
	tokIdent tokenKind = iota
	tokString
	tokSymbol
	tokOther
)

type token struct {
	kind tokenKind
	val  string
}

func (t token) is(kind tokenKind, val string) bool {
	return t.kind == kind && t.val == val
}

type gradleProject struct {
	path string
	dir  string
}

func parseSettings(src string) ([]gradleProject, error) {
	toks, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	var includes []gradleProject
	overrides := map[string]string{}
	for i := 0; i < len(toks); {
		t := toks[i]
		if t.is(tokIdent, "includeBuild") || t.is(tokIdent, "includeFlat") {
			return nil, errKeepWhole
		}
		if t.is(tokIdent, "include") {
			projects, next, ok := parseInclude(toks, i+1)
			if !ok {
				return nil, errKeepWhole
			}
			includes = append(includes, projects...)
			i = next
			continue
		}
		if t.is(tokIdent, "project") && i+1 < len(toks) && toks[i+1].is(tokSymbol, "(") {
			next, rec, ok := parseProjectAssign(toks, i)
			if !ok {
				return nil, errKeepWhole
			}
			if rec != nil {
				overrides[rec.path] = rec.dir
			}
			i = next
			continue
		}
		if t.is(tokSymbol, ".") && i+1 < len(toks) && toks[i+1].is(tokIdent, "projectDir") {
			return nil, errKeepWhole
		}
		if t.is(tokIdent, "projectDir") && i+1 < len(toks) && toks[i+1].is(tokSymbol, "=") {
			return nil, errKeepWhole
		}
		i++
	}
	return assembleProjects(includes, overrides), nil
}

func assembleProjects(includes []gradleProject, overrides map[string]string) []gradleProject {
	rootDir := "."
	if dir, ok := overrides[":"]; ok {
		rootDir = dir
	}
	out := []gradleProject{{path: ":", dir: rootDir}}
	seen := map[string]bool{":": true}
	for _, inc := range includes {
		if seen[inc.path] {
			continue
		}
		seen[inc.path] = true
		dir := inc.dir
		if over, ok := overrides[inc.path]; ok {
			dir = over
		}
		out = append(out, gradleProject{path: inc.path, dir: dir})
	}
	return out
}

func parseInclude(toks []token, i int) ([]gradleProject, int, bool) {
	if i >= len(toks) {
		return nil, i, false
	}
	paren := toks[i].is(tokSymbol, "(")
	if paren {
		i++
	}
	var projects []gradleProject
	expectArg := true
	for i < len(toks) {
		t := toks[i]
		if paren && t.is(tokSymbol, ")") {
			if expectArg && len(projects) > 0 {
				return nil, i, false
			}
			return projects, i + 1, true
		}
		if t.is(tokSymbol, ",") {
			if expectArg {
				return nil, i, false
			}
			expectArg = true
			i++
			continue
		}
		if !expectArg {
			break
		}
		if t.kind != tokString {
			return nil, i, false
		}
		proj, dir, ok := normalizeProject(t.val)
		if !ok {
			return nil, i, false
		}
		projects = append(projects, gradleProject{path: proj, dir: dir})
		expectArg = false
		i++
	}
	if paren {
		return nil, i, false
	}
	if expectArg {
		return nil, i, false
	}
	return projects, i, true
}

// parseProjectAssign reads project("...").projectDir = file("...").
// A project() call that does not assign projectDir is skipped. Any other
// projectDir assignment makes ok false and the command stays whole.
func parseProjectAssign(toks []token, i int) (next int, rec *gradleProject, ok bool) {
	args, after, wellFormed, allStrings := parseCall(toks, i+1)
	if !wellFormed {
		return 0, nil, false
	}
	if isProjectDirAssign(toks, after) {
		if !allStrings || len(args) != 1 {
			return 0, nil, false
		}
		end, dir, good := parseFileCall(toks, after)
		if !good {
			return 0, nil, false
		}
		proj, _, normOK := normalizeProject(args[0])
		if !normOK {
			return 0, nil, false
		}
		clean, dirOK := cleanDirArg(dir)
		if !dirOK {
			return 0, nil, false
		}
		return end, &gradleProject{path: proj, dir: clean}, true
	}
	if allStrings {
		return after, nil, true
	}
	return i + 1, nil, true
}

func isProjectDirAssign(toks []token, i int) bool {
	return i+2 < len(toks) &&
		toks[i].is(tokSymbol, ".") &&
		toks[i+1].is(tokIdent, "projectDir") &&
		toks[i+2].is(tokSymbol, "=")
}

func parseFileCall(toks []token, i int) (end int, dir string, ok bool) {
	j := i + 3
	if j >= len(toks) || toks[j].kind != tokIdent || (toks[j].val != "file" && toks[j].val != "File") {
		return 0, "", false
	}
	j++
	if j >= len(toks) || !toks[j].is(tokSymbol, "(") {
		return 0, "", false
	}
	args, after, well, allStrings := parseCall(toks, j)
	if !well || !allStrings || len(args) != 1 {
		return 0, "", false
	}
	return after, args[0], true
}

func parseCall(toks []token, i int) (args []string, after int, wellFormed, allStrings bool) {
	if i >= len(toks) || !toks[i].is(tokSymbol, "(") {
		return nil, 0, false, false
	}
	i++
	allStrings = true
	expectArg := true
	depth := 1
	for i < len(toks) {
		t := toks[i]
		if t.is(tokSymbol, "(") {
			depth++
			allStrings = false
			expectArg = false
			i++
			continue
		}
		if t.is(tokSymbol, ")") {
			depth--
			if depth == 0 {
				if expectArg && len(args) > 0 {
					return nil, 0, false, false
				}
				return args, i + 1, true, allStrings
			}
			i++
			continue
		}
		if depth != 1 {
			i++
			continue
		}
		if t.is(tokSymbol, ",") {
			if expectArg {
				return nil, 0, false, false
			}
			expectArg = true
			i++
			continue
		}
		if !expectArg {
			allStrings = false
			i++
			continue
		}
		if t.kind == tokString {
			args = append(args, t.val)
		} else {
			allStrings = false
			args = append(args, t.val)
		}
		expectArg = false
		i++
	}
	return nil, 0, false, false
}

func normalizeProject(s string) (proj, dir string, ok bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\\", "/"))
	if s == "" || strings.HasPrefix(s, "/") || filepath.IsAbs(s) {
		return "", "", false
	}
	if !strings.HasPrefix(s, ":") {
		s = ":" + s
	}
	body := strings.TrimPrefix(s, ":")
	if body == "" {
		return ":", ".", true
	}
	parts := strings.Split(body, ":")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || leavesWorkDir(part) {
			return "", "", false
		}
	}
	dir = path.Clean(strings.Join(parts, "/"))
	if leavesWorkDir(dir) {
		return "", "", false
	}
	return s, dir, true
}

func cleanDirArg(s string) (string, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\\", "/"))
	if s == "" {
		return "", false
	}
	if strings.HasPrefix(s, "/") || filepath.IsAbs(s) {
		return filepath.Clean(s), true
	}
	return path.Clean(s), true
}

func tokenize(src string) ([]token, error) {
	src = strings.TrimPrefix(src, "\uFEFF")
	var toks []token
	for i := 0; i < len(src); {
		c := src[i]
		if isSpace(c) {
			i++
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '/' {
			i += 2
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			i += 2
			closed := false
			for i+1 < len(src) {
				if src[i] == '*' && src[i+1] == '/' {
					i += 2
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, errKeepWhole
			}
			continue
		}
		if c == '"' || c == '\'' {
			if i+2 < len(src) && src[i+1] == c && src[i+2] == c {
				return nil, errKeepWhole
			}
			lit, next, err := scanString(src, i)
			if err != nil {
				return nil, err
			}
			toks = append(toks, token{kind: tokString, val: lit})
			i = next
			continue
		}
		if isIdentStart(c) {
			j := i + 1
			for j < len(src) && isIdentCont(src[j]) {
				j++
			}
			toks = append(toks, token{kind: tokIdent, val: src[i:j]})
			i = j
			continue
		}
		if strings.ContainsRune("()[]{}.,=;:", rune(c)) {
			toks = append(toks, token{kind: tokSymbol, val: src[i : i+1]})
			i++
			continue
		}
		toks = append(toks, token{kind: tokOther, val: src[i : i+1]})
		i++
	}
	return toks, nil
}

func scanString(src string, i int) (string, int, error) {
	q := src[i]
	i++
	var b strings.Builder
	for i < len(src) {
		c := src[i]
		if c == '\\' {
			if i+1 >= len(src) {
				return "", 0, errKeepWhole
			}
			n := src[i+1]
			switch n {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			default:
				b.WriteByte(n)
			}
			i += 2
			continue
		}
		if c == '\n' || c == '\r' {
			return "", 0, errKeepWhole
		}
		if c == q {
			return b.String(), i + 1, nil
		}
		b.WriteByte(c)
		i++
	}
	return "", 0, errKeepWhole
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentCont(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9') || c >= 0x80
}
