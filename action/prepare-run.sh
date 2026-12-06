#!/usr/bin/env bash
# When run is set, write a one-command tests file (bash -lc of that script)
# and a config that keeps an existing file's policy. Prints the config path.
# Prints nothing when run is empty.
set -euo pipefail

repo=$(cd "${SKIPTRACE_REPO_ROOT:?}" && pwd)
script=${SKIPTRACE_RUN_SCRIPT:-}
workdir=${SKIPTRACE_WORKDIR:-.}
if [[ -z "$script" ]]; then
  exit 0
fi
if [[ -z "$workdir" ]]; then
  workdir="."
fi

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=config-files.sh
source "$here/config-files.sh"

dest=${RUNNER_TEMP:-${TMPDIR:-/tmp}}
mkdir -p "$dest"
tests=$(mktemp "$dest/skiptrace-run-tests.XXXXXX.json")
cfg=$(mktemp "$dest/skiptrace-run.XXXXXX.json")

jq -n --arg script "$script" --arg cwd "$workdir" \
  '{commands:[{name:"run",argv:["bash","-lc",$script],cwd:$cwd}]}' > "$tests"

policy=""
if [[ -n "${SKIPTRACE_CONFIG_INPUT:-}" ]]; then
  policy=$SKIPTRACE_CONFIG_INPUT
  if [[ "$policy" != /* ]]; then
    policy="$repo/$policy"
  fi
else
  mapfile -t found < <(config_files_found "$repo")
  if [[ ${#found[@]} -gt 1 ]]; then
    echo "skiptrace: multiple config files found (set the config input): ${found[*]}" >&2
    exit 1
  fi
  if [[ ${#found[@]} -eq 1 ]]; then
    policy=${found[0]}
  fi
fi

if [[ -n "$policy" ]]; then
  config_as_json "$policy" | jq --arg tests "$tests" '.tests = $tests' > "$cfg"
else
  jq -n --arg tests "$tests" '{version:1,tests:$tests}' > "$cfg"
fi
printf '%s\n' "$cfg"
