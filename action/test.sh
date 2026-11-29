#!/usr/bin/env bash
# Checks the action helpers that do not need a runner.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
select="$root/action/select-command.sh"
store="$root/action/store-path.py"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

got=$(SKIPTRACE_COMMAND=run bash "$select")
[[ "$got" == "run" ]] || { echo "run: $got"; exit 1; }

got=$(SKIPTRACE_COMMAND=setup bash "$select")
[[ "$got" == "setup" ]] || { echo "setup: $got"; exit 1; }

got=$(SKIPTRACE_COMMAND=auto GITHUB_EVENT_NAME=push GITHUB_REF=refs/heads/main DEFAULT_BRANCH=main bash "$select")
[[ "$got" == "record" ]] || { echo "auto main: $got"; exit 1; }

got=$(SKIPTRACE_COMMAND=auto GITHUB_EVENT_NAME=pull_request GITHUB_REF=refs/pull/1/merge DEFAULT_BRANCH=main bash "$select")
[[ "$got" == "run" ]] || { echo "auto pr: $got"; exit 1; }

got=$(SKIPTRACE_COMMAND=auto GITHUB_EVENT_NAME=push GITHUB_REF=refs/heads/main DEFAULT_BRANCH=trunk bash "$select")
[[ "$got" == "run" ]] || { echo "auto other default: $got"; exit 1; }

if SKIPTRACE_COMMAND=nope bash "$select" 2>"$tmp/err"; then
  echo "bad command should fail" >&2
  exit 1
fi

printf '%s\n' '{"version":1,"tests":"tests.json","store":{"path":".skiptrace/store"}}' > "$tmp/skiptrace.json"
got=$(python3 "$store" "$tmp" "$tmp/skiptrace.json")
[[ "$got" == "$tmp/.skiptrace/store" ]] || { echo "store relative: $got"; exit 1; }

printf '%s\n' '{"version":1,"tests":"tests.json","store":{"path":"/var/skiptrace"}}' > "$tmp/abs.json"
got=$(python3 "$store" "$tmp" "$tmp/abs.json")
[[ "$got" == "/var/skiptrace" ]] || { echo "store absolute: $got"; exit 1; }

got=$(python3 "$store" "$tmp")
[[ "$got" == "$tmp/.skiptrace/store" ]] || { echo "store search: $got"; exit 1; }

mkdir -p "$tmp/empty"
got=$(python3 "$store" "$tmp/empty")
[[ "$got" == "$tmp/empty/.skiptrace/store" ]] || { echo "store default: $got"; exit 1; }

echo "action helpers ok"
