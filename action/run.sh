#!/usr/bin/env bash
# Run skiptrace record or run with the flags this action exposes.
set -euo pipefail

bin=${SKIPTRACE_BIN:?}
cmd=${SKIPTRACE_RUN:?}
repo=${SKIPTRACE_REPO_ROOT:?}
here=$(cd "$(dirname "$0")" && pwd)
config=$(bash "$here/config-path.sh")
args=("$cmd" --repo "$repo")
if [[ -n "$config" ]]; then
  args+=(--config "$config")
fi
if [[ -n "${SKIPTRACE_OBSERVER:-}" ]]; then
  args+=(--observer "$SKIPTRACE_OBSERVER")
fi
if [[ -n "${SKIPTRACE_OVERHEAD_BUDGET:-}" ]]; then
  args+=(--overhead-budget "$SKIPTRACE_OVERHEAD_BUDGET")
fi
if [[ "${SKIPTRACE_NO_OVERHEAD_BUDGET:-}" == "true" ]]; then
  args+=(--no-overhead-budget)
fi
exec "$bin" "${args[@]}"
