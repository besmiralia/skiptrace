#!/usr/bin/env bash
# Checks the action helpers that do not need a runner.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
select="$root/action/select-command.sh"
store="$root/action/store-path.sh"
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
got=$(bash "$store" "$tmp" "$tmp/skiptrace.json")
[[ "$got" == "$tmp/.skiptrace/store" ]] || { echo "store relative: $got"; exit 1; }

printf '%s\n' '{"version":1,"tests":"tests.json","store":{"path":"/var/skiptrace"}}' > "$tmp/abs.json"
got=$(bash "$store" "$tmp" "$tmp/abs.json")
[[ "$got" == "/var/skiptrace" ]] || { echo "store absolute: $got"; exit 1; }

got=$(bash "$store" "$tmp")
[[ "$got" == "$tmp/.skiptrace/store" ]] || { echo "store search: $got"; exit 1; }

mkdir -p "$tmp/empty"
got=$(bash "$store" "$tmp/empty")
[[ "$got" == "$tmp/empty/.skiptrace/store" ]] || { echo "store default: $got"; exit 1; }

cfg="$root/action/config-path.sh"
got=$(SKIPTRACE_CONFIG_INPUT=from-input SKIPTRACE_CONFIG=from-env bash "$cfg")
[[ "$got" == "from-input" ]] || { echo "config input: $got"; exit 1; }
got=$(SKIPTRACE_CONFIG=from-env bash "$cfg")
[[ "$got" == "from-env" ]] || { echo "config env: $got"; exit 1; }
got=$(bash "$cfg")
[[ -z "$got" ]] || { echo "config empty: $got"; exit 1; }

fp="$root/action/store-fingerprint.sh"
got=$(bash "$fp" "$tmp/missing-store")
[[ "$got" == "none" ]] || { echo "fingerprint missing: $got"; exit 1; }
mkdir -p "$tmp/store"
echo one > "$tmp/store/a"
fp1=$(bash "$fp" "$tmp/store")
fp2=$(bash "$fp" "$tmp/store")
[[ "$fp1" == "$fp2" && "$fp1" != "none" ]] || { echo "fingerprint stable: $fp1 $fp2"; exit 1; }
echo two > "$tmp/store/b"
fp3=$(bash "$fp" "$tmp/store")
[[ "$fp3" != "$fp1" ]] || { echo "fingerprint changed: $fp3"; exit 1; }

keys="$root/action/cache-key.sh"
keyenv=(env PREFIX=skiptrace GITHUB_REF_NAME=main GITHUB_RUN_ID=9 GITHUB_RUN_ATTEMPT=1 GITHUB_JOB=test RUNNER_OS=Linux RUNNER_ARCH=X64)
out=$("${keyenv[@]}" bash "$keys")
branch=$(printf '%s\n' "$out" | sed -n 's/^branch=//p')
any=$(printf '%s\n' "$out" | sed -n 's/^any=//p')
primary=$(printf '%s\n' "$out" | sed -n 's/^primary=//p')
[[ "$branch" == "skiptrace-Linux-X64-main~" ]] || { echo "cache branch: $branch"; exit 1; }
[[ "$any" == "skiptrace-Linux-X64-" ]] || { echo "cache any: $any"; exit 1; }
[[ "$primary" == skiptrace-Linux-X64-main~9-1-test-* ]] || { echo "cache primary: $primary"; exit 1; }
out2=$(env PREFIX=skiptrace GITHUB_REF_NAME=main-experiment GITHUB_RUN_ID=9 GITHUB_RUN_ATTEMPT=1 GITHUB_JOB=test RUNNER_OS=Linux RUNNER_ARCH=X64 bash "$keys")
other=$(printf '%s\n' "$out2" | sed -n 's/^primary=//p')
[[ "$other" == "$branch"* ]] && { echo "main cache key is a prefix of main-experiment: $other"; exit 1; }

action="$root/action.yml"
if grep -E 'actions/cache(/restore|/save)?@v[0-5]([^0-9]|$)' "$action" >/dev/null; then
  echo "action.yml pins actions/cache before v6" >&2
  exit 1
fi
grep -q 'uses: actions/cache/restore@v6' "$action" || { echo "cache restore must be v6"; exit 1; }
grep -q 'uses: actions/cache/save@v6' "$action" || { echo "cache save must be v6"; exit 1; }

echo "action helpers ok"
