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

prep="$root/action/prepare-run.sh"
plat="$root/action/platform.sh"
got=$(SKIPTRACE_REPO_ROOT="$tmp" SKIPTRACE_RUN_SCRIPT= bash "$prep")
[[ -z "$got" ]] || { echo "prepare empty: $got"; exit 1; }
got=$(SKIPTRACE_REPO_ROOT="$tmp/empty" SKIPTRACE_RUN_SCRIPT='pnpm run test:web' SKIPTRACE_WORKDIR=apps/web bash "$prep")
[[ -f "$got" ]] || { echo "prepare config missing: $got"; exit 1; }
jq -e --arg t "bash -lc" '.tests != ""' "$got" >/dev/null
tests=$(jq -r .tests "$got")
jq -e --arg cwd apps/web '.commands[0].argv == ["bash","-lc","pnpm run test:web"] and .commands[0].cwd == $cwd' "$tests" >/dev/null
printf '%s\n' '{"version":1,"tests":"tests.json","store":{"path":"custom-store"},"ignore":[".git/**"]}' > "$tmp/empty/skiptrace.json"
got=$(SKIPTRACE_REPO_ROOT="$tmp/empty" SKIPTRACE_RUN_SCRIPT='pnpm test' bash "$prep")
jq -e '.store.path == "custom-store" and .ignore == [".git/**"] and .tests != "tests.json"' "$got" >/dev/null

outf="$tmp/platform-out"
GITHUB_OUTPUT="$outf" RUNNER_OS=Linux SKIPTRACE_REPO_ROOT="$tmp" bash "$plat"
grep -q 'mode=skiptrace' "$outf" || { echo "platform linux"; exit 1; }
if GITHUB_OUTPUT="$tmp/platform-err-out" RUNNER_OS=macOS SKIPTRACE_REPO_ROOT="$tmp" bash "$plat" 2>"$tmp/platform-err"; then
  echo "platform macos without run should fail" >&2
  exit 1
fi
mark="$tmp/fell-back"
GITHUB_OUTPUT="$tmp/platform-fb" RUNNER_OS=macOS SKIPTRACE_REPO_ROOT="$tmp" SKIPTRACE_WORKDIR=. SKIPTRACE_RUN_SCRIPT="touch '$mark'" bash "$plat"
[[ -f "$mark" ]] || { echo "platform fallback did not run"; exit 1; }

install="$root/action/install.sh"
fake="$tmp/bin/skiptrace"
mkdir -p "$tmp/bin"
printf '%s\n' '#!/usr/bin/env bash' 'echo skiptrace dev' > "$fake"
chmod +x "$fake"
pathfile="$tmp/gh-path"
outf="$tmp/gh-out"
: > "$pathfile"
PATH="/usr/bin:/bin" GITHUB_PATH="$pathfile" GITHUB_OUTPUT="$outf" SKIPTRACE_BIN="$fake" bash "$install"
[[ "$(cat "$pathfile")" == "$tmp/bin" ]] || { echo "install path: $(cat "$pathfile")"; exit 1; }
grep -q "bin=$fake" "$outf" || { echo "install output"; exit 1; }
: > "$pathfile"
PATH="$tmp/bin:/usr/bin:/bin" GITHUB_PATH="$pathfile" GITHUB_OUTPUT="$outf" SKIPTRACE_BIN="$fake" bash "$install"
[[ ! -s "$pathfile" ]] || { echo "install path duplicated: $(cat "$pathfile")"; exit 1; }
: > "$pathfile"
PATH="$tmp/bin-extra:/usr/bin:/bin" GITHUB_PATH="$pathfile" GITHUB_OUTPUT="$outf" SKIPTRACE_BIN="$fake" bash "$install"
[[ "$(cat "$pathfile")" == "$tmp/bin" ]] || { echo "install path prefix: $(cat "$pathfile")"; exit 1; }

yaml=$(mktemp -d)
printf '%s\n' 'version: 1
store:
  path: .skiptrace/store
ignore:
  - ".git/**"' > "$yaml/skiptrace.yaml"
got=$(bash "$store" "$yaml" "$yaml/skiptrace.yaml")
[[ "$got" == "$yaml/.skiptrace/store" ]] || { echo "yaml store relative: $got"; exit 1; }
printf '%s\n' 'store:
  path: /var/skiptrace' > "$yaml/abs.yaml"
got=$(bash "$store" "$yaml" "$yaml/abs.yaml")
[[ "$got" == "/var/skiptrace" ]] || { echo "yaml store absolute: $got"; exit 1; }
got=$(bash "$store" "$yaml")
[[ "$got" == "$yaml/.skiptrace/store" ]] || { echo "yaml store search: $got"; exit 1; }
got=$(SKIPTRACE_REPO_ROOT="$yaml" SKIPTRACE_RUN_SCRIPT='pnpm test' bash "$prep" 2>"$yaml/prep-err") || { echo "prepare yaml: $(cat "$yaml/prep-err")"; exit 1; }
[[ -f "$got" ]] || { echo "prepare yaml config missing: $got"; exit 1; }
jq -e '.store.path == ".skiptrace/store" and .ignore == [".git/**"] and .tests != "tests.yaml"' "$got" >/dev/null
cp "$yaml/skiptrace.yaml" "$yaml/skiptrace.json"
if bash "$store" "$yaml" >/dev/null 2>"$yaml/err"; then
  echo "yaml and json together should fail" >&2
  exit 1
fi
grep -q "multiple config files" "$yaml/err" || { echo "multiple message: $(cat "$yaml/err")"; exit 1; }

echo "action helpers ok"
