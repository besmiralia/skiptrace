#!/usr/bin/env bash
# Print the config file for this step.
# The action input wins. Otherwise SKIPTRACE_CONFIG, which is the CLI search order.
set -euo pipefail

if [[ -n "${SKIPTRACE_GENERATED_CONFIG:-}" ]]; then
  printf '%s\n' "$SKIPTRACE_GENERATED_CONFIG"
elif [[ -n "${SKIPTRACE_CONFIG_INPUT:-}" ]]; then
  printf '%s\n' "$SKIPTRACE_CONFIG_INPUT"
elif [[ -n "${SKIPTRACE_CONFIG:-}" ]]; then
  printf '%s\n' "$SKIPTRACE_CONFIG"
fi
