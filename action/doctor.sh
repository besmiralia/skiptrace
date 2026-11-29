#!/usr/bin/env bash
# Run skiptrace doctor. Exit 3 means no watcher: warn and continue, matching the CLI.
set -euo pipefail

bin=${SKIPTRACE_BIN:?}
repo=${SKIPTRACE_REPO_ROOT:?}
args=(doctor --repo "$repo")
if [[ -n "${SKIPTRACE_CONFIG:-}" ]]; then
  args+=(--config "$SKIPTRACE_CONFIG")
fi

set +e
"$bin" "${args[@]}"
code=$?
set -e
if [[ "$code" -eq 3 ]]; then
  echo "::warning title=skiptrace doctor::No file watcher is available. Commands will run and nothing will be stored."
  exit 0
fi
exit "$code"
