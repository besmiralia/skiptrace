#!/usr/bin/env bash
# Print the skiptrace command for this job: run, record, or setup.
set -euo pipefail

cmd=${SKIPTRACE_COMMAND:-auto}
case "$cmd" in
  run|record|setup)
    printf '%s\n' "$cmd"
    ;;
  auto)
    default=${DEFAULT_BRANCH:-main}
    if [[ "${GITHUB_EVENT_NAME:-}" == "push" && "${GITHUB_REF:-}" == "refs/heads/${default}" ]]; then
      printf '%s\n' record
    else
      printf '%s\n' run
    fi
    ;;
  *)
    echo "skiptrace: command must be run, record, setup, or auto (got: $cmd)" >&2
    exit 2
    ;;
esac
