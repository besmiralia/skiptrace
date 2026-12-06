# Go

A Go `go test` command that can select more than one package becomes one command per package that has tests. Each package is skipped on its own. A package that does not import a change stays skipped. An edit under that package, or in a package it imports, reruns it.

`go test ./...` is the usual entry. `go list` runs during preparation, so a new package is picked up without editing the tests file.

```yaml
commands:
  - name: go
    argv: [go, test, ./...]
    cwd: .
```

The name gains the package directory: `go` and `./orders` become `go/orders`, running `go test -count=1 ./orders`. Packages with no tests are left out. A package that imports them still records their source, because `go test` opens those files.

Omit the config file and these defaults apply: the tests file is `tests.yaml` or `tests.json` (whichever one you added), store `.skiptrace/store`, observer `auto`. Write `skiptrace.yaml` only to change one of them. `skiptrace.json` is the same fields.

Download modules before the run if the tests should work offline (`go mod download`, `GOPROXY=off`).

## What stays one command

- A path that names one package, such as `./orders`.
- An unknown `go test` flag.
- A list of `.go` files.
- `-c`, `-o`, and a profile file (`-coverprofile`, `-cpuprofile`, `-memprofile`, `-blockprofile`, `-mutexprofile`, `-trace`). Those flags share one output path, so every package would write the same file.

Two paths (`./orders` and `./billing`) are split. `go test ./...` from a directory that has `go.work` and no `go.mod` is split across the modules in that workspace. One discovered package is still rewritten, because the original `./...` would not run it.

Expanded commands get `-count=1` when the argv has no `-count`, so Go's test cache does not hide the file reads. A command that is not split is not rewritten.

## What reruns the package

`go.mod`, `go.sum`, `go.work`, and `go.work.sum` at the module root and in every parent up to the repository root are inputs of every Go command when those files exist, and so is `vendor/modules.txt`. A module change reruns the list.

Adding a package directory changes the parent directory listing, which reruns the packages that recorded the parent. The new package runs as well.

`//go:embed` files are opened while the package builds, so an edit to an embedded file reruns that package. `GOFLAGS`, `GOOS`, `GOARCH`, `CGO_ENABLED`, `GOEXPERIMENT`, and `GODEBUG` are part of the command. Changing them reruns it.

## Names after the split

`always_run` and `always_skip` match the parent name before the split. `always_skip` of `go` skips that entry as one command. `always_run` of `go` runs every package it expands to, except a package whose own name matches `always_skip`. After the split the names are `go/orders` and `go/billing`, so `go/**` matches those packages and `go/billing` matches one of them.
