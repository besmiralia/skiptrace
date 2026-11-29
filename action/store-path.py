#!/usr/bin/env python3
"""Print the store directory skiptrace will use, absolute."""

import json
import os
import sys


def from_file(repo, path):
    with open(path, encoding="utf-8") as fh:
        cfg = json.load(fh)
    store = (cfg.get("store") or {}).get("path") or os.path.join(".skiptrace", "store")
    if os.path.isabs(store):
        return store
    return os.path.join(repo, store)


def main():
    repo = os.path.abspath(sys.argv[1])
    config = sys.argv[2] if len(sys.argv) > 2 else ""
    if config:
        if not os.path.isfile(config):
            sys.exit(f"skiptrace: config not found: {config}")
        print(from_file(repo, config))
        return
    found = []
    for name in ("skiptrace.json", ".skiptrace.json", os.path.join(".skiptrace", "config.json")):
        path = os.path.join(repo, name)
        if os.path.isfile(path):
            found.append(path)
    if len(found) > 1:
        sys.exit(
            "skiptrace: multiple config files found (set the config input): "
            + ", ".join(found)
        )
    if len(found) == 1:
        print(from_file(repo, found[0]))
        return
    print(os.path.join(repo, ".skiptrace", "store"))


if __name__ == "__main__":
    main()
