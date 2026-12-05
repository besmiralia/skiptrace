# skiptrace

skiptrace runs the test commands you list, remembers the files each one read, and on the next run skips a command whose inputs are unchanged. It skips a whole command, never a single test inside that command. A command runs whenever skiptrace is not sure: no earlier passing run, a changed file, a recent failure, or no way to watch file access.

It is a local Linux tool. There is no service, account, or upload. Records stay in a directory in the repository (`.skiptrace/store` by default).

## Install

Download a release archive for Linux amd64 or arm64 from this repository's GitHub Releases. A release is a `vX.Y.Z` tag. Merging to `main` does not publish one.

```bash
tar -xzf skiptrace_1.0.1_linux_amd64.tar.gz
sudo install -m 0755 skiptrace /usr/local/bin/skiptrace
```

The `.deb` and `.rpm` on the same release install `skiptrace` to `/usr/bin` and `skiptrace-observer` to `/usr/libexec/skiptrace/skiptrace-observer` with `cap_sys_admin+ep`.

To build from this repository instead, Go 1.27 is required. That binary prints `dev` from `skiptrace version`.

```bash
go build -o skiptrace ./cmd/skiptrace
```

Put `skiptrace` on `PATH`. File access is watched with `strace`, which must be installed, or with the `skiptrace-observer` helper when that helper is installed and allowed to run. `skiptrace doctor` reports which of those works on this machine.

## First run

From the repository root:

```bash
skiptrace doctor
skiptrace record
skiptrace run
```

`doctor` prints the platform, whether each watcher works, and which one `auto` will use. It exits 0 when at least one works, and 3 when none does.

`record` runs every command and stores an observation when the watch of that command was complete. Use it the first time, and again after you change the command list.

`run` plans first, then executes only the commands that cannot be skipped. A later `run` with the same tree prints `SKIP` for each command whose recorded inputs still match.

```text
prepare 40ms / budget 5000ms
SKIP go/orders (matched)
PASS go/billing
FAIL py/api (exit 1)
```

`record` does not print the prepare line. Each command is `PASS` or `FAIL`, with `recorded` when an observation was stored:

```text
PASS go/orders recorded
```

Those lines are the whole report. The test command's own output is kept for the record and is not printed. A failing command shows its exit code on the `FAIL` line.

Exit 0 means every selected command passed or was skipped. Exit 1 means a command failed. Exit 2 means the config or the tests file could not be loaded.

`skiptrace gc` deletes old records from the local store. `skiptrace version` prints the release tag and commit, or `dev` for a binary built from source.

## The two files

Commit both files. Python, Java, and Node commands run as written. A Go `go test` command that selects more than one package is split into one command per package. Every other command runs as written.

`skiptrace.json` at the repository root:

```json
{
  "version": 1,
  "tests": "tests.json",
  "store": { "path": ".skiptrace/store" },
  "observer": { "kind": "auto" },
  "overhead": {
    "max_prepare": "5s",
    "max_ratio": 0.10,
    "on_exceed": "run-all"
  }
}
```

`tests.json`, the path named by `tests`:

```json
{
  "commands": [
    {
      "name": "go/orders",
      "argv": ["go", "test", "-count=1", "./orders"],
      "cwd": "."
    }
  ]
}
```

| Field | Meaning |
|---|---|
| `name` | Shown in the output. Also the name `always_run` and `always_skip` match. |
| `argv` | The program and its arguments. Run directly, with no shell and no extra flags added. |
| `cwd` | Directory to run in, relative to the repository root. `.` is the root. |

A command that needs a shell is an `sh -c` argv, which is what the Java fixture does: `["sh", "-c", "cd src && javac App.java AppTest.java && java AppTest"]`.

Unknown fields are an error. `lang` is accepted and ignored; it does not change the command.

Config search order, first match wins:

1. `--config PATH`
2. `SKIPTRACE_CONFIG`
3. `skiptrace.json`
4. `.skiptrace.json`
5. `.skiptrace/config.json`

If more than one of the last three exists, skiptrace stops and asks for `--config`. `--repo PATH` sets the repository root when the current directory is outside it.

`.skiptrace/` is gitignored. Commit the two JSON files, not the store.

## Run less of the suite

A run takes as long as the commands it still has to execute. A command is skipped only when nothing it read has changed, so a command that reads the whole tree reruns on almost any edit. One command for the whole suite reruns all of it. One command per area reruns the area that read the change.

Python, split by directory:

```json
{
  "commands": [
    {
      "name": "py/core",
      "argv": ["python3", "-m", "pytest", "-q", "tests/core"],
      "cwd": "."
    },
    {
      "name": "py/api",
      "argv": ["python3", "-m", "pytest", "-q", "tests/api"],
      "cwd": "."
    }
  ]
}
```

A change under `tests/api` or in a module only that command imports reruns `py/api`. `py/core` stays skipped.

Eligible `pytest` and `python -m unittest discover` commands split per test file when there are two or more files. The name gains the file path: `py` and `tests/test_orders.py` become `py/tests/test_orders.py`. For unittest discovery, the import root must match the command's working directory. For example, use `discover -s tests -t .` when `tests` is a package. Suite-wide failure limits (`pytest -x` or `--maxfail`, and unittest `--failfast`), shared reports such as `--junitxml`, and unsupported options keep commands whole. You can still write one entry per file yourself:

```json
{
  "commands": [
    {
      "name": "py/test_orders",
      "argv": ["python3", "-m", "pytest", "-q", "tests/test_orders.py"],
      "cwd": "."
    },
    {
      "name": "py/test_billing",
      "argv": ["python3", "-m", "pytest", "-q", "tests/test_billing.py"],
      "cwd": "."
    }
  ]
}
```

Go does this from one command. `go test ./...` is expanded, with `go list`, into one command per package that has tests. Packages with no tests are left out; a package that imports them still records their source. The command name gains the package directory: `go` and `./orders` become `go/orders`, running `go test -count=1 ./orders`.

```json
{
  "commands": [
    {
      "name": "go",
      "argv": ["go", "test", "./..."],
      "cwd": "."
    }
  ]
}
```

An edit under `orders`, or in a package `orders` imports, reruns `go/orders`. A package that does not import the change stays skipped. A path that names one package, such as `./orders`, is left as one command. Two paths (`./orders` and `./billing`) are split. `go test ./...` from a directory that has `go.work` and no `go.mod` is split across the modules in that workspace.

`go list` runs during preparation, so a new package is picked up without editing the tests file. Adding that package directory changes the parent directory listing, which reruns the packages that recorded the parent. The new package runs as well.

Expanded commands get `-count=1` when the argv has no `-count`, so Go's test cache does not hide the file reads. A command that is not split is not rewritten. `-c`, `-o`, and a profile file (`-coverprofile`, `-cpuprofile`, and the other single output paths) stay one command, because every package would write the same file. An unknown `go test` flag also stays one command.

`go.mod` and `go.sum` at the repository root are recorded as inputs of every command when those files exist, so a module change reruns the list.

`package.json`, `package-lock.json`, `pnpm-lock.yaml`, and `yarn.lock` at the repository root are recorded the same way. Editing `package-lock.json` reruns every command, including a command that never opens the lockfile. A pnpm or Yarn lockfile change does too. Yarn Classic and Yarn Berry both use `yarn.lock`.

Generated trees are not inputs. The defaults ignore `.git/**` and `.skiptrace/**`, and they do not record `**/target/**`, `**/build/**`, or `**/__pycache__/**`. A command that only opens class files or build output will not notice a source edit. Keep compile and test in the same command when the tests do not open the sources themselves:

```json
{
  "commands": [
    {
      "name": "java/core",
      "argv": ["mvn", "-B", "-q", "-pl", "core", "test"],
      "cwd": "."
    },
    {
      "name": "java/api",
      "argv": ["mvn", "-B", "-q", "-pl", "api", "test"],
      "cwd": "."
    }
  ]
}
```

Gradle work done inside a daemon is outside the process skiptrace is watching. Pass `--no-daemon` (or set `org.gradle.daemon=false`) so the build's own process opens the files.

Commands run one at a time, in the order they appear in the tests file.

## Starting points

These are complete files for a repository that already has its toolchain installed. Adjust the paths to match the tree, then `skiptrace record` once.

Go, when the root has `go.mod`. Download modules before the run if the tests should work offline (`go mod download`, `GOPROXY=off`).

```json
{
  "version": 1,
  "tests": "tests.json",
  "store": { "path": ".skiptrace/store" },
  "observer": { "kind": "auto" }
}
```

```json
{
  "commands": [
    {
      "name": "go",
      "argv": ["go", "test", "./..."],
      "cwd": "."
    }
  ]
}
```

Python with pytest. Point `argv` at the interpreter that has the test dependencies, for example a virtualenv's `python`. Set `PYTHONDONTWRITEBYTECODE=1` in the environment so Python opens the `.py` files instead of cached bytecode.

```json
{
  "commands": [
    {
      "name": "py/unit",
      "argv": ["python3", "-m", "pytest", "-q", "tests"],
      "cwd": "."
    }
  ]
}
```

The checked-in Python fixture uses the standard library runner instead of pytest:

```json
{
  "commands": [
    {
      "name": "py/unit",
      "argv": ["python3", "-m", "unittest", "discover", "-s", "tests", "-p", "test_*.py"],
      "cwd": "."
    }
  ]
}
```

Java with Maven. `mvn test` and `mvn verify` keep the reactor together. You can list individual modules explicitly if their dependencies are already available to Maven:

```json
{
  "commands": [
    {
      "name": "java/core",
      "argv": ["mvn", "-B", "-q", "-o", "-pl", "core", "test"],
      "cwd": "."
    }
  ]
}
```

`-o` is Maven's offline switch. Resolve dependencies once before relying on it. A repository with no Maven build can compile and run in one command, as the Java fixture does.

Eligible `gradle test` commands split by project. Bare `gradle check` stays whole because it may run verification tasks in projects that have no test sources.

Node 24. `npm test`, `pnpm test`, and `yarn test` run the `test` script in a child process, and that process stays in the trace. `node --test` with two or more files becomes one command per file, including `.ts` files unless the argv passes `--no-strip-types` (Node 24) or `--no-experimental-strip-types`. `npm test --workspaces`, `pnpm -r test`, and `yarn workspaces foreach test` become one command per workspace. A single file stays one command. Files the test opens under `node_modules` are inputs, so leave that directory out of `ignore` and `outputs`. Vite and Vitest cache directories (`.vite` and `.vite-temp`) are always outputs, including when a config sets its own `outputs` list. A cache directory created during the command is left out of the parent directory listing, so the next run can skip without those directories existing yet. Use a one-shot script. A watch process keeps reading after the command skiptrace is tracing has finished, and `--watch` is not split.

`vitest run` and `jest`, including an `npm test` / `pnpm test` / `yarn test` script that is exactly that command, stay one process. skiptrace records the files each test file loaded and the next run executes only the test files whose inputs changed. The package.json read is the one in the command's `cwd`. Watch mode, coverage, sharding, a browser or typecheck project, a script joined with `&&`, and workspace fanout stay one command and are not selected. `node --test` is unchanged.

```json
{
  "commands": [
    {
      "name": "node/orders",
      "argv": ["npm", "test"],
      "cwd": "orders"
    },
    {
      "name": "node/billing",
      "argv": ["pnpm", "test"],
      "cwd": "billing"
    }
  ]
}
```

`yarn test` is the same shape. The checked-in Node fixture runs Yarn Classic (1.x). Yarn Berry (2 and later) also works: its `yarn test` runs the script in a child, and the fixture calls it as `corepack yarn@4.12.0 test` so the Berry `yarn.lock` stays the one on disk.

TypeScript on Node 24 is the same command with a `.ts` file. Node strips the types and opens the source, so an edit to that file reruns the command:

```json
{
  "commands": [
    {
      "name": "ts/unit",
      "argv": ["node", "--test", "test/app.test.ts"],
      "cwd": "."
    }
  ]
}
```

`npm test` can point at that same `node --test` script. Type stripping drops `import type` and does not open that module. Put `tsc --noEmit` in the same argv when a type-only change must rerun the command. When the tests run JavaScript that `tsc` emitted, keep `tsc` in that argv too, and list the emit directory in `outputs` (for example `dist/**`).

Any other program works the same way. `argv` is whatever you already use in CI. Eligible Go, Python, Gradle, and Node test commands split by package, file, project, or workspace. `cargo test -p orders` and any argv the splitter does not recognize stay as written.

## Commands to force or drop

`always_run` and `always_skip` are lists of globs matched against the command `name` and its `cwd`. They do not match source paths. `always_run` wins when both match. A skipped command is not executed and is not recorded, so it cannot invent a pass. A command is matched before it is split. `always_skip` of `go` skips that entry as one command. `always_run` of `go` runs every package it expands to, except a package whose own name matches `always_skip`. After the split, the names are `go/orders` and `go/billing`, so a pattern of `go/**` matches those packages and a pattern of `go/billing` matches one of them. The same rule applies to a Python file (`py/tests/test_orders.py`), a Gradle project (`java/core`), and a Node file or workspace.

```json
{
  "version": 1,
  "tests": "tests.json",
  "always_run": ["e2e/**", "java/integration"],
  "always_skip": ["slow/**"]
}
```

To ignore a path that should not count as an input, use `ignore`, not `always_skip`. `ignore` keeps the tests running and leaves that path out of the comparison. The default is `[".git/**", ".skiptrace/**"]`.

## Preparation time

Before the first command starts, skiptrace loads config, opens the store, and hashes inputs. That work has its own cap, separate from how long the tests run.

The default cap is 5 seconds. When at least half of the commands have a recorded duration, the cap is the smaller of 5 seconds and 10 percent of those durations. If preparation would exceed the cap, every command runs. The summary line then ends with `(overhead exceeded)`.

Raise the cap for a large repository:

```json
"overhead": {
  "max_prepare": "120s",
  "max_ratio": 0.10,
  "on_exceed": "run-all"
}
```

`--overhead-budget 30s` overrides `max_prepare` for one invocation. `--no-overhead-budget` turns the cap off.

## When a command still runs

skiptrace skips a command only when a complete observation of an earlier passing run is in the store and every recorded input still has the same contents. Anything else runs:

| What you see | Why |
|---|---|
| `PASS` or `FAIL` on a first run | Nothing has been stored for that command yet. |
| `PASS` after an edit | A recorded input changed, or the command's `argv`, `cwd`, or environment changed. The environment is part of the command identity. GitHub Actions run ids and names that look like secrets are left out; `PATH`, `GOFLAGS`, and similar variables are not. |
| `PASS` after a failure | A failure in the recent history forces another run. A failing command is not reused as a skip. |
| `(overhead exceeded)` | Planning ran past the preparation cap, so the whole list runs. |
| `doctor` exits 3 | Neither `strace` nor the helper can watch files. The commands still run, and nothing is stored, so a later run cannot skip. Install `strace`, or install `skiptrace-observer`. |

`--observer` overrides `observer.kind` in the config. The values are `auto`, `strace`, and `fanotify-helper`.

## CI

On GitHub Actions, one step installs a release, installs `strace` when it is missing, runs `skiptrace doctor`, and caches the store. The job needs `actions: write` so that save can run. Install the toolchain in an earlier step. Linux traces the command. Any other OS runs a `run` script as itself.

```yaml
name: tests
on:
  push:
    branches: [main]
  pull_request:

permissions:
  contents: read
  actions: write

jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6

      - uses: besmiralia/skiptrace@latest
        with:
          run: pnpm run test:web
          working-directory: apps/web
          overhead-budget: 120s
```

`run` is one shell script. skiptrace traces `bash -lc` of that string. On a runner that is not Linux, the action runs the same string and does not try to skip. An empty `run` keeps the tests file. A `skiptrace.json` in the repository still supplies policy (ignore globs, store path); its tests path is not used when `run` is set. With no config file, the defaults are what runs.

A tests file is for splitting one suite into commands that skip separately. A Go `go test` line in that file is split per package. The `run` input is one shell script: that script skips or runs as a whole.

```yaml
      - uses: besmiralia/skiptrace@latest
        with:
          config: skiptrace.json
```

`@latest` is a tag that a push to `main` moves, so this step follows the action. Pin that tag to a commit SHA when the step should stay still. `version` pins the binary (`latest` or `v1.0.1`). Release tags stay on the commit they were created from.

`command` defaults to `auto`. A push to the default branch runs `record`. Every other event runs `run`. `record` runs every command and stores what each one read. `run` reuses the cached store and executes only the commands that read something new.

On GitHub Actions, `run` and `record` append to the job summary: how many commands were skipped, how many ran, and the total time. The total is time spent in skiptrace plus time spent in the commands that ran. The counts are commands. A Go `go test ./...` entry counts as one command per package. A `pnpm test` command is one command, whether or not that process skips cases of its own. The binary writes that summary, so `version` or `bin` has to be a build that includes it.

The cache key starts with `cache-key` (default `skiptrace`), then the runner OS, arch, and branch. A pull request restores its own store first, then a store saved for the same OS and arch. The first job on a cold cache runs everything and fills the store. A successful command that leaves the store unchanged does not upload another copy.

`command: setup` installs skiptrace, runs doctor, and stops. The step output `bin` is the binary path, for a job that calls skiptrace from its own script.

If `doctor` exits 3, the commands still run and nothing is stored, so the next job cannot skip. The step warns and continues.

| input | default | meaning |
|---|---|---|
| `command` | `auto` | `run`, `record`, `setup`, or `auto` |
| `run` | | Shell script, the same text as a step's `run`. Traced as `bash -lc`. Empty uses the tests file |
| `working-directory` | | Directory for `run`, relative to the repository root |
| `config` | | `--config`. Empty uses the search order |
| `repo` | the workspace | `--repo` |
| `version` | `latest` | release tag, or `latest`. Ignored when `bin` is set |
| `bin` | | binary to use instead of a release |
| `cache` | `true` | restore the store, and save it when the command succeeds and the store changed |
| `cache-key` | `skiptrace` | prefix of the cache key |
| `install-strace` | `true` | `apt-get install strace` when `strace` is missing |
| `observer` | | `--observer`: `auto`, `strace`, or `fanotify-helper` |
| `overhead-budget` | | `--overhead-budget`, for example `30s` |
| `no-overhead-budget` | `false` | `--no-overhead-budget` |

`examples/github-actions/skiptrace.yml` builds this repository and runs `record`, then `run`, against the Go fixture. That workflow is for this repository. The step above is the one to copy.

`skiptrace gc` removes records older than `gc.max_age` (720 hours by default) after a command has more stored runs than `gc.keep_per_command` (8 by default). Records are shared across branches of the same repository: a passing observation is reused wherever the inputs still match, including after a branch switch.

## Releasing

A merge to `main` runs the test workflow. It does not publish a release. Publishing happens only when an annotated semver tag is pushed, and `.github/workflows/release.yml` runs GoReleaser.

Cut the release from a commit that is already on `main` and whose tests passed:

```bash
git checkout main
git pull
git tag -a v1.2.3 -m "skiptrace v1.2.3"
git push origin v1.2.3
```

`v1.2.3` is a stable release. `v1.2.3-rc.1` is marked prerelease. The workflow rejects a lightweight tag. Leave a version tag on the commit where it was created, and ship the next patch version for a fix. The `latest` tag is the Actions ref from the CI section. A push to `main` moves it, and that move does not publish a release.

The tag is the version. GoReleaser injects it with `-X` into `skiptrace version` and into the version stored on records. Nothing in the source tree is edited to bump a version number.

GoReleaser builds `skiptrace` and `skiptrace-observer` for `linux/amd64` and `linux/arm64` (`CGO_ENABLED=0`, `-trimpath`), packs both into one `.tar.gz` per architecture, builds the deb and rpm, and writes `SHA256SUMS` over the artifacts. Those files are the GitHub Release.

v1.0.0 is the first release. The commands this repository implements are the v1 contract, so the first tag is v1.0.0. v1.0.1 is that same release with the MIT license.

Checksum signing and an Artifactory upload are not part of the workflow. Both need a release key and a repository URL, and neither is stored in this repository. `SHA256SUMS` is what a later signing step would sign.

## Flags

| Flag | Commands | Meaning |
|---|---|---|
| `--config PATH` | `run`, `record`, `doctor`, `gc` | Config file. Skips the search order. |
| `--repo PATH` | `run`, `record`, `doctor`, `gc` | Repository root. |
| `--observer NAME` | `run`, `record` | `auto`, `strace`, or `fanotify-helper`. |
| `--overhead-budget DUR` | `run`, `record` | Overrides `overhead.max_prepare`. Example: `30s`. |
| `--no-overhead-budget` | `run`, `record` | Disables the preparation cap. |
| `--format text\|json` | `doctor` | `text` is the default. |

The design notes, including the observer, the record format, and the cases that refuse a skip, are in [docs/spec.md](docs/spec.md). The commands above are the ones the v1 binary implements.
