#!/usr/bin/env bash
# Print a content hash of the store, or "none" when the directory is absent.
# Used to skip a cache upload when record/run did not change the store.
set -euo pipefail

dir=${1:-}
if [[ -z "$dir" || ! -d "$dir" ]]; then
  echo none
  exit 0
fi
(
  cd "$dir"
  find . -type f -print0 | sort -z | xargs -0 -r sha256sum | sha256sum | awk '{print $1}'
)
