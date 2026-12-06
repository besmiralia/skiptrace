# Building and releasing

skiptrace is a Linux tool. The commands users run are `run`, `record`, `doctor`, `gc`, and `version`. Design notes, including the observer, the record format, and the cases that refuse a skip, are in [spec.md](spec.md). How each language selects tests is in [go.md](go.md), [python.md](python.md), [java.md](java.md), and [typescript.md](typescript.md).

## Build

Go 1.27 is required. A binary built this way prints `dev` from `skiptrace version`.

```bash
go build -o skiptrace ./cmd/skiptrace
go build -o skiptrace-observer ./cmd/skiptrace-observer
```

Put `skiptrace` on `PATH`. File access is watched with `strace`, or with `skiptrace-observer` when that helper is installed and allowed to run.

Tests:

```bash
go test -tags skiptrace_fake ./... -count=1
```

## Where a language lives

Each language is a `strategy.Strategy`. `internal/expand.BuiltinFactory` is the list, in selection order: Go, Python, Java, Vitest, Jest, then the Node test runner that TypeScript and JavaScript use. The first strategy whose `Applies` is true owns the command.

`Expand` turns one command into smaller commands (a Go package, a Python file, a Gradle project, a TypeScript file or workspace). Jest and Vitest implement `FileSelector`: one process, one record per test file. Maven `test` implements `TraceSelector`: one command, tests chosen from the files each test opened. A command the strategy does not fully understand is left as written, and the tests still run.

To add a language, implement `strategy.Strategy` in a new package and pass `New()` to `BuiltinFactory`. Names of expanded commands use `cmdsplit.ChildName`.

## Release

A merge to `main` runs the test workflow. It does not publish a release. Publishing happens only when an annotated semver tag is pushed, and `.github/workflows/release.yml` runs GoReleaser.

Cut the release from a commit that is already on `main` and whose tests passed:

```bash
git checkout main
git pull
git tag -a vX.Y.Z -m "skiptrace vX.Y.Z"
git push origin vX.Y.Z
```

`vX.Y.Z` is a stable release. `vX.Y.Z-rc.1` is marked prerelease. The workflow rejects a lightweight tag. Leave a version tag on the commit where it was created, and ship the next patch version for a fix. The current release is v1.5.0. Its CLI archive is `skiptrace_1.5.0_linux_amd64.tar.gz` (and `linux_arm64`).

The `latest` tag is the Actions ref. A push to `main` moves it, and that move does not publish a release. `version: v1.5.0` on the action pins the CLI. `uses: besmiralia/skiptrace@latest` follows the action.

The tag is the version. GoReleaser injects it with `-X` into `skiptrace version` and into the version stored on records. Nothing in the source tree is edited to bump a version number.

GoReleaser builds `skiptrace` and `skiptrace-observer` for `linux/amd64` and `linux/arm64` (`CGO_ENABLED=0`, `-trimpath`), packs both into one `.tar.gz` per architecture, builds the deb and rpm, and writes `SHA256SUMS` over the artifacts. Those files are the GitHub Release. The packages install `skiptrace` to `/usr/bin` and `skiptrace-observer` to `/usr/libexec/skiptrace/` with `cap_sys_admin+ep`.

v1.0.0 is the first release. v1.0.1 is that same release with the MIT license. v1.4.0 splits a Go `go test` command into one command per package. v1.5.0 selects tests for Python, Java, and TypeScript the same way, including Jest, Vitest, and Maven `test`.

Checksum signing and an Artifactory upload are not part of the workflow. Both need a release key and a repository URL, and neither is stored in this repository. `SHA256SUMS` is what a later signing step would sign.
