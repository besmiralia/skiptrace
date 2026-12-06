#!/usr/bin/env bash
# Print the absolute store directory named by the skiptrace config.
set -euo pipefail

repo=$(cd "$1" && pwd)
config=${2:-}
here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=config-files.sh
source "$here/config-files.sh"

if ! command -v jq >/dev/null 2>&1; then
  echo "skiptrace: jq is required to read the store path" >&2
  exit 1
fi

store_of() {
  local file=$1 store
  store=$(config_as_json "$file" | jq -r '(.store.path // "") | if . == "" then ".skiptrace/store" else . end')
  if [[ "$store" == /* ]]; then
    printf '%s\n' "$store"
  else
    printf '%s\n' "$repo/$store"
  fi
}

if [[ -n "$config" ]]; then
  if [[ ! -f "$config" ]]; then
    echo "skiptrace: config not found: $config" >&2
    exit 1
  fi
  store_of "$config"
  exit 0
fi

mapfile -t found < <(config_files_found "$repo")
if [[ ${#found[@]} -gt 1 ]]; then
  echo "skiptrace: multiple config files found (set the config input): ${found[*]}" >&2
  exit 1
fi
if [[ ${#found[@]} -eq 1 ]]; then
  store_of "${found[0]}"
  exit 0
fi
printf '%s\n' "$repo/.skiptrace/store"
