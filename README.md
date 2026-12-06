# skiptrace

skiptrace runs the tests you already run and, the next time, skips a test that read nothing new. A small edit reruns the tests that opened the files you changed. The rest stay skipped, so the run takes as long as the tests that can see the change.

It is a local Linux tool. There is no service, account, or upload. Records stay in `.skiptrace/store` in the repository.

These examples use the **1.5.0** CLI (`skiptrace version` prints `v1.5.0`).

## What you can expect

A test is skipped only when skiptrace has a complete record of an earlier passing run and every file that run read still matches. Anything uncertain runs the test: the first run, a changed file, a changed command or environment, a recent failure, a machine with no file watcher, or planning that ran past its time budget.

You keep the test command you already use. skiptrace remembers what that command read. It does not replace the test runner.

How small a skipped test is depends on the command:

| Command | What is skipped on its own |
|---|---|
| Go `go test` over more than one package | one package |
| pytest or `python -m unittest discover` | one test file |
| Gradle `test` | one project |
| Maven `test` | individual tests, inside that one Maven command |
| TypeScript `node --test`, and an npm, pnpm, or yarn script that runs it | one file, or one workspace |
| Jest or Vitest | one test file, inside one process |
| Any other command | the whole command |

Flags that keep a command whole, and a file you can copy, are in the language guides: [Go](docs/go.md), [Python](docs/python.md), [Java](docs/java.md), [TypeScript](docs/typescript.md).

The test command's own output is kept for the record and is not printed. You see one line per test skiptrace decided:

```text
prepare 40ms / budget 5000ms
SKIP go/orders (matched)
SKIP web/src/a.test.ts (matched)
PASS web/src/b.test.ts
PASS java/core tests=2/40
FAIL py/tests/test_api.py (exit 1)
```

`SKIP` was not executed. `PASS` and `FAIL` ran. `tests=2/40` means that command ran 2 of 40 tests. Exit 0 means every selected test passed or was skipped. Exit 1 means a test failed. Exit 2 means the config or the tests file could not be loaded.

`record` does not print the prepare line. Each line is `PASS` or `FAIL`, with `recorded` when an observation was stored:

```text
PASS go/orders recorded
```

## What changed in 1.5.0

1.4.0 split a Go `go test` command into one command per package. 1.5.0 does the same kind of selection for the other runners:

- Python, Gradle `test`, and TypeScript (`node --test`, including workspaces) become one command per file, project, or workspace.
- Jest and Vitest stay one process and run only the test files whose inputs changed.
- Maven `test` stays one command and runs only the tests that opened a changed file.
- Planning may use up to 30 percent of the recorded test time. For a large tree, raise that cap to `30s` (below).

## Install

Download the Linux archive for amd64 or arm64 from this repository's GitHub Releases. The 1.5.0 archive is `skiptrace_1.5.0_linux_amd64.tar.gz` (or `linux_arm64`).

```bash
tar -xzf skiptrace_1.5.0_linux_amd64.tar.gz
sudo install -m 0755 skiptrace /usr/local/bin/skiptrace
```

The `.deb` and `.rpm` on the same release install `skiptrace` to `/usr/bin` and `skiptrace-observer` to `/usr/libexec/skiptrace/skiptrace-observer`.

File access is watched with `strace`, which must be installed, or with `skiptrace-observer` when that helper is installed. `skiptrace doctor` reports which one this machine will use. It exits 0 when at least one works, and 3 when none does. The tests still run in that case, and nothing is stored, so a later run cannot skip.

Building from this repository is in [docs/developer.md](docs/developer.md).

## First run

Add `tests.yaml` or `tests.json`, described in the next section, then from the repository root:

```bash
skiptrace doctor
skiptrace record
skiptrace run
```

`record` runs every test and stores an observation when the watch of that test was complete. Use it the first time, and again after you change the command list.

`run` plans first, then executes only the tests that cannot be skipped. A later `run` with the same tree prints `SKIP` for each one whose recorded inputs still match.

`skiptrace gc` deletes old records from the local store. `skiptrace version` prints the release tag and commit, or `dev` for a binary built from source.

## The tests file

`tests.yaml` names the commands you already run. `tests.json` is the same file in JSON. `run` and `record` require one of them. `doctor` does not read either file.

With no config file, skiptrace uses whichever one of `tests.yaml`, `tests.yml`, and `tests.json` exists. More than one of those is an error; set `tests` in the config to choose.

A config file is optional. Write `skiptrace.yaml` only to change a default, such as `always_run`, `ignore`, or the preparation cap. A field you leave out keeps its default. In that YAML file, a missing `tests` means `tests.yaml`. `skiptrace.json` is the same fields; a missing `tests` there means `tests.json`.

```yaml
version: 1
tests: tests.yaml
store:
  path: .skiptrace/store
observer:
  kind: auto
ignore:
  - ".git/**"
  - ".skiptrace/**"
outputs:
  - "**/target/**"
  - "**/build/**"
  - "**/__pycache__/**"
overhead:
  max_prepare: 5s
  max_ratio: 0.30
  on_exceed: run-all
```

```yaml
commands:
  - name: unit
    argv: [your-test-runner, test]
    cwd: .
```

Quote two kinds of YAML values. `true` and `false` are booleans, so the program `true` is written `"true"`. A value that starts with `*` is an alias, so a glob such as `**/target/**` is written in quotes.

| Field | Meaning |
|---|---|
| `name` | Shown in the output. Also the name `always_run` and `always_skip` match. |
| `argv` | The program and its arguments. Run directly, with no shell and no extra flags added. |
| `cwd` | Directory to run in, relative to the repository root. `.` is the root. |

A command that needs a shell is an `sh -c` argv, for example `[sh, -c, "cd src && javac App.java AppTest.java && java AppTest"]`.

Unknown fields are an error in either format. `lang` is accepted and ignored; it does not change the command.

`--config PATH` is used when it is set, then `SKIPTRACE_CONFIG`. Otherwise skiptrace reads the one file it finds among `skiptrace.yaml` (the one to write), `skiptrace.yml`, `skiptrace.json`, those three names with a leading dot, and `.skiptrace/config.yaml`, `.skiptrace/config.yml`, or `.skiptrace/config.json`. If none of these exist, the defaults above are used. More than one of them is an error, and skiptrace asks for `--config`. `--repo PATH` sets the repository root when the current directory is outside it.

`.skiptrace/` is gitignored. Commit `tests.yaml` or `tests.json`. Commit `skiptrace.yaml` when you change a default. Do not commit the store.

Commands run one at a time, in the order they appear. A command with no row in the table above skips or runs as a whole: one command for the entire suite reruns all of it when any recorded input changes.

Generated trees are not inputs. The defaults leave out `.git/**` and `.skiptrace/**`, and they do not record `**/target/**`, `**/build/**`, or `**/__pycache__/**`. A test that only opens compiled output will not notice a source edit. The language guides say when compile and test belong in the same command.

## Always run, or leave a path out

`always_run` and `always_skip` are lists of globs matched against the command `name` and its `cwd`. They do not match source paths. `always_run` wins when both match. A skipped command is not executed and is not recorded, so it cannot invent a pass.

A command is matched before it is split. `always_skip` of `unit` skips that entry as one command. `always_run` of `unit` runs every test it expands to, except a test whose own name matches `always_skip`. After the split, match the names you see in the output (`go/orders`, `py/tests/test_orders.py`).

```yaml
version: 1
tests: tests.yaml
always_run:
  - "e2e/**"
always_skip:
  - slow/**
```

To ignore a path that should not count as an input, use `ignore`, not `always_skip`. `ignore` keeps the tests running and leaves that path out of the comparison. The default is `.git/**` and `.skiptrace/**`.

## Preparation time

Before the first test starts, skiptrace loads config, opens the store, and hashes inputs. That work has its own cap, separate from how long the tests run.

The default cap is 5 seconds. When at least half of the tests have a recorded duration, the cap is the smaller of 5 seconds and 30 percent of those durations. If preparation would exceed the cap, every test runs. The summary line then ends with `(overhead exceeded)`.

Raise the cap for a large repository:

```yaml
overhead:
  max_prepare: 30s
  max_ratio: 0.30
  on_exceed: run-all
```

`--overhead-budget 30s` overrides `max_prepare` for one invocation. `--no-overhead-budget` turns the cap off.

## When a test still runs

| What you see | Why |
|---|---|
| `PASS` or `FAIL` on a first run | Nothing has been stored for that test yet. |
| `PASS` after an edit | A recorded input changed, or the command's `argv`, `cwd`, or environment changed. `PATH` and toolchain variables count. GitHub Actions run ids and names that look like secrets are left out. |
| `PASS` after a failure | A failure in the recent history forces another run. A failing test is not reused as a skip. |
| `tests=2/40` | The command stayed one process and ran the tests whose inputs changed. |
| `(overhead exceeded)` | Planning ran past the preparation cap, so the whole list runs. |
| `doctor` exits 3 | Neither `strace` nor the helper can watch files. The tests still run, and nothing is stored. Install `strace`, or install `skiptrace-observer`. |

`--observer` overrides `observer.kind` in the config. The values are `auto`, `strace`, and `fanotify-helper`.

## CI

On GitHub Actions, one step installs the 1.5.0 CLI, installs `strace` when it is missing, runs `skiptrace doctor`, and caches the store. The job needs `actions: write` so that save can run. Install the toolchain in an earlier step. Linux traces the command. Any other OS runs a `run` script as itself and does not try to skip.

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
          version: v1.5.0
          run: pnpm run test:web
          working-directory: apps/web
          overhead-budget: 30s
```

`version: v1.5.0` is the CLI this step installs. `latest` follows the newest GitHub Release instead. `@latest` on `uses` is the action ref: a push to `main` moves it. Pin that ref to a commit SHA when the step itself should stay still.

`run` is one shell script. skiptrace traces `bash -lc` of that string. That script skips or runs as a whole, and the repository needs neither a tests file nor a config file. A tests file is how one suite becomes tests that skip separately. An empty `run` uses `tests.yaml` or `tests.json`. A config file in the repository still supplies policy (ignore globs, store path); its tests path is not used when `run` is set. Reading a YAML config from the action needs `python3` on the runner. With no config file, the defaults above are what runs.

```yaml
      - uses: besmiralia/skiptrace@latest
        with:
          version: v1.5.0
          config: skiptrace.yaml
```

`command` defaults to `auto`. A push to the default branch runs `record`. Every other event runs `run`. `record` runs every test and stores what each one read. `run` reuses the cached store and executes only the tests that read something new.

On GitHub Actions, `run` and `record` append to the job summary: how many lines were skipped, how many ran, and the total time. The total is time spent in skiptrace plus time spent in the tests that ran. The counts are the lines skiptrace prints. A split Go, Python, Gradle, or TypeScript command counts one line per package, file, or project. Jest and Vitest count one line per test file, and the time is the one process. A Maven `test` command is one line; `tests=2/40` on that line is how many tests ran. The 1.5.0 binary writes that summary.

The cache key starts with `cache-key` (default `skiptrace`), then the runner OS, arch, and branch. A pull request restores its own store first, then a store saved for the same OS and arch. The first job on a cold cache runs everything and fills the store. A successful command that leaves the store unchanged does not upload another copy.

`command: setup` installs skiptrace, runs doctor, and stops. The step output `bin` is the binary path, for a job that calls skiptrace from its own script.

If `doctor` exits 3, the tests still run and nothing is stored, so the next job cannot skip. The step warns and continues.

| input | default | meaning |
|---|---|---|
| `command` | `auto` | `run`, `record`, `setup`, or `auto` |
| `run` | | Shell script, the same text as a step's `run`. Traced as `bash -lc`. Empty uses the tests file |
| `working-directory` | | Directory for `run`, relative to the repository root |
| `config` | | `--config`. Empty uses the search order |
| `repo` | the workspace | `--repo` |
| `version` | `latest` | CLI release tag, or `latest`. This README pins `v1.5.0`. Ignored when `bin` is set |
| `bin` | | binary to use instead of a release |
| `cache` | `true` | restore the store, and save it when the command succeeds and the store changed |
| `cache-key` | `skiptrace` | prefix of the cache key |
| `install-strace` | `true` | `apt-get install strace` when `strace` is missing |
| `observer` | | `--observer`: `auto`, `strace`, or `fanotify-helper` |
| `overhead-budget` | | `--overhead-budget`, for example `30s` |
| `no-overhead-budget` | `false` | `--no-overhead-budget` |

`examples/github-actions/skiptrace.yml` builds this repository and runs `record`, then `run`, against the Go fixture. That workflow is for this repository. The step above is the one to copy.

Records are shared across branches of the same repository. A passing observation is reused wherever the inputs still match, including after a branch switch. `skiptrace gc` removes records older than `gc.max_age` (720 hours by default) after a command has more stored runs than `gc.keep_per_command` (8 by default).

## Flags

| Flag | Commands | Meaning |
|---|---|---|
| `--config PATH` | `run`, `record`, `doctor`, `gc` | `skiptrace.yaml` or `skiptrace.json`. Skips the search order. |
| `--repo PATH` | `run`, `record`, `doctor`, `gc` | Repository root. |
| `--observer NAME` | `run`, `record` | `auto`, `strace`, or `fanotify-helper`. |
| `--overhead-budget DUR` | `run`, `record` | Overrides `overhead.max_prepare`. Example: `30s`. |
| `--no-overhead-budget` | `run`, `record` | Disables the preparation cap. |
| `--format text\|json` | `doctor` | `text` is the default. |

## Guides

- [Go](docs/go.md)
- [Python](docs/python.md)
- [Java](docs/java.md)
- [TypeScript](docs/typescript.md), including Jest and Vitest
- [Building and releasing](docs/developer.md)
