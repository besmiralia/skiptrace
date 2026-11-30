#!/usr/bin/env bash
# Linux runs skiptrace. Any other OS runs the run script as bash -lc, or
# fails when that script was not set.
set -euo pipefail

repo=${SKIPTRACE_REPO_ROOT:?}
script=${SKIPTRACE_RUN_SCRIPT:-}
workdir=${SKIPTRACE_WORKDIR:-}

if [[ "${RUNNER_OS}" == "Linux" ]]; then
  echo "mode=skiptrace" >> "$GITHUB_OUTPUT"
  exit 0
fi

if [[ -z "$script" ]]; then
  echo "skiptrace runs on Linux. This runner is ${RUNNER_OS}." >&2
  exit 1
fi

echo "mode=fallback" >> "$GITHUB_OUTPUT"
if [[ -z "$workdir" ]]; then
  workdir="."
fi
if [[ "$workdir" != /* ]]; then
  workdir="$repo/$workdir"
fi
cd "$workdir"
exec bash -lc "$script"
