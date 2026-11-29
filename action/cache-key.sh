#!/usr/bin/env bash
# Print primary, branch, and fallback cache keys as GITHUB_OUTPUT lines.
# The branch portion ends with '~', which cannot appear in a git ref, so a
# shorter ref is not a prefix of a longer one. The primary key adds a per-job
# suffix so two jobs in one run, and a re-run, do not reserve the same key.
set -euo pipefail

prefix=${PREFIX:?}
os=${RUNNER_OS:?}
arch=${RUNNER_ARCH:?}
ref="${GITHUB_REF_NAME}~"
uniq="${GITHUB_RUN_ID}-${GITHUB_RUN_ATTEMPT}-${GITHUB_JOB}-$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')"
printf 'primary=%s\n' "${prefix}-${os}-${arch}-${ref}${uniq}"
printf 'branch=%s\n' "${prefix}-${os}-${arch}-${ref}"
printf 'any=%s\n' "${prefix}-${os}-${arch}-"
