#!/usr/bin/env bash
# Install a skiptrace release binary, or use SKIPTRACE_BIN when it is already set.
set -euo pipefail

if [[ -n "${SKIPTRACE_BIN:-}" ]]; then
  if [[ ! -x "$SKIPTRACE_BIN" ]]; then
    echo "skiptrace: bin is not executable: $SKIPTRACE_BIN" >&2
    exit 1
  fi
  dest=$SKIPTRACE_BIN
  "$dest" version
else
  repo=${SKIPTRACE_REPO:-besmiralia/skiptrace}
  version=${SKIPTRACE_VERSION:-latest}
  arch_raw=${RUNNER_ARCH:-$(uname -m)}
  case "$arch_raw" in
    X64|x86_64|amd64) arch=amd64 ;;
    ARM64|aarch64|arm64) arch=arm64 ;;
    *)
      echo "skiptrace: unsupported arch: $arch_raw" >&2
      exit 1
      ;;
  esac

  if [[ "$version" == "latest" ]]; then
    token=${GITHUB_TOKEN:-${GH_TOKEN:-}}
    curl_auth=()
    if [[ -n "$token" ]]; then
      curl_auth=(-H "Authorization: Bearer $token")
    fi
    tag=$(curl -fsSL "${curl_auth[@]}" \
      -H "Accept: application/vnd.github+json" \
      "https://api.github.com/repos/${repo}/releases/latest" \
      | jq -r .tag_name)
  else
    tag=$version
    [[ "$tag" == v* ]] || tag="v${tag}"
  fi
  if [[ ! "$tag" =~ ^v[0-9] ]]; then
    echo "skiptrace: release tag not found (got: $tag)" >&2
    exit 1
  fi

  ver=${tag#v}
  asset="skiptrace_${ver}_linux_${arch}.tar.gz"
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  base="https://github.com/${repo}/releases/download/${tag}"
  curl -fsSL -o "$work/$asset" "$base/$asset"
  curl -fsSL -o "$work/SHA256SUMS" "$base/SHA256SUMS"
  (
    cd "$work"
    grep -F "  ${asset}" SHA256SUMS | sha256sum -c -
  )
  bindir=${SKIPTRACE_BIN_DIR:-${RUNNER_TEMP:-$(mktemp -d)}/skiptrace}
  mkdir -p "$bindir"
  tar -C "$bindir" -xzf "$work/$asset" skiptrace
  chmod +x "$bindir/skiptrace"
  dest="$bindir/skiptrace"
  echo "Installed skiptrace ${tag}"
  "$dest" version
fi

# Later steps can call skiptrace. A directory already on PATH is left alone
# so a second action in the same job does not change PATH.
if [[ -n "${GITHUB_PATH:-}" ]]; then
  dir=$(dirname "$dest")
  found=0
  IFS=: read -ra entries <<< "${PATH}"
  for entry in "${entries[@]}"; do
    if [[ "$entry" == "$dir" ]]; then
      found=1
      break
    fi
  done
  if [[ "$found" -eq 0 ]]; then
    printf '%s\n' "$dir" >> "$GITHUB_PATH"
  fi
fi
if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
  printf 'bin=%s\n' "$dest" >> "$GITHUB_OUTPUT"
fi
