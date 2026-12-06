# skiptrace: technical specification (v1)

Status: v1, merged on `main`. Target repository: `github.com/besmiralia/skiptrace` (private).
Owner: Besmir Alia. Date: 2026-11-28.

skiptrace is a self-hosted test impact analysis (TIA) tool. It runs each test command under a file-access observer, stores the files the command read with their content hashes, and on later runs skips a test whose recorded inputs are unchanged. A command it can split becomes one command per package, file, project, or workspace. Jest, Vitest, and Maven `test` stay one process and run only the tests whose inputs changed. A command with no strategy skips or runs as a whole. It ships as one Go binary plus one small privileged helper. It talks to no external service.

## Locked decisions

Besmir decided these. The spec treats them as fixed.

| # | Decision |
|---|---|
| L1 | Implementation language is Go. |
| L2 | Primary observer is the privileged `skiptrace-observer` helper (fanotify, `cap_sys_admin+ep` only). Fallback is strace. `LD_PRELOAD` is not in v1. Signed RPM/DEB stubs package the helper for Artifactory pipelines (no keys in-repo). |
| L3 | v1 is file-level only. Entity-level tracking (packages, classes, functions) is a later extension. |
| L4 | Storage: gzipped JSON files only in v1. No SQLite. Local directory store; HTTP/Artifactory record store is out of v1 scope. |
| L5 | Repository: `github.com/besmiralia/skiptrace` (private). This spec does not create it. |
| L6 | Enterprise: least privilege, signed binaries, Artifactory. |
| L7 | v1 scope: core engine, CLI, and working CI examples for Go, Python, and Java, with fixture projects for each language and an air-gap-friendly GitHub Actions workflow. |
| R1 | Overhead budget (section 1.5). Preparation must not cost more than the tests it might skip. If it would, skiptrace stops planning and runs every command. |
| R2 | Branch switching (section 3.15). Records are not partitioned by branch. One local store is shared across branches and worktrees of the same repository. GC keeps distinct input sets so switching back still hits. |
| R3 | Each language is a strategy. The factory in `internal/expand` tries them in order and the first strategy whose `Applies` is true owns the command. `go test` is expanded with `go list` into one command per package (section 6.1). pytest and unittest are expanded by test file without running a collector (section 6.2). Eligible Gradle tests are expanded by project without invoking the build. Maven reactors stay whole (section 6.3). `node --test`, and npm, pnpm, and yarn test commands that run it, are expanded by test file; a command that runs every workspace is expanded by workspace (section 6.4). Commands come from an explicit tests file. With no config file, exactly one of `tests.yaml`, `tests.yml`, and `tests.json` is used. A config file is optional YAML or JSON; a missing file uses the built-in defaults (section 4.5). A single unit, an unknown flag, or a build file the strategy does not fully understand leaves the command whole. |
| R4 | **Closed for v1:** config is optional YAML or JSON. `skiptrace.yaml` is the file to write by hand. `skiptrace.json` is the same fields. When present it is one path in the section 4.5 search order. A missing file uses built-in defaults. Commands are listed only in the explicit tests file. CLI subcommands: `run`, `record`, `doctor`, `gc` only. |

Closed decision **Q23 / R1 (overhead, section 1.5):** preparation-time budget defaults to `5s` and 30 percent of the recorded suite (`overhead.max_ratio` `0.30`), configurable via the config file (`overhead.max_prepare`, `overhead.max_ratio`, `overhead.on_exceed`) and CLI (`--overhead-budget`, `--no-overhead-budget`). This caps planning/hashing/store work before tests start, not test runtime or `kill_grace` / `flush_timeout`. Large repositories may raise `max_prepare` (and optionally `max_ratio`).

## Contents

1. Architecture overview
2. Instrumentation approach for Linux
3. Data model for the dependency map
4. CLI interface and commands
5. CI integration patterns
6. Language-specific extensions
7. Edge cases
8. Testing strategy for the tool
9. Repository name and project structure
10. Closed for this v1

Sections 1.5, 3.15, 4.5.1, and 5.2 cover the overhead budget, branch switching, `always_run` / `always_skip`, and adoption.

Appendix A restates the closed v1 scope. Appendix B lists sources. Appendix C lists facts this spec did not verify and the assumptions it makes.

## Invariant: when in doubt, run

Every rule in this spec serves one invariant:

> skiptrace skips a test, or a whole command, only when it holds a complete observation of a previous passing run, and every recorded input still has the recorded value. Any doubt, error, missing capability, or unknown state means that test or command runs.

Recording more inputs than the command needed is safe. It lowers the skip rate and never causes a wrong skip. Recording fewer inputs than the command needed is a correctness bug. When a design choice trades skip rate against completeness, completeness wins.

---

## 1. Architecture overview

### 1.1 Design scope

skiptrace is built around these rules:

- The unit of skipping is a test skiptrace can name: a Go package, a Python or TypeScript file, a Gradle project, a Jest or Vitest file, or a Maven test. A command with no strategy skips or runs as a whole.
- Inputs are observed at runtime, not predicted from import graphs.
- A result is reusable on any branch when the inputs hash the same.
- Missing files and directory listings are inputs too.
- Network use makes a result non-reusable by default.

Out of scope for skiptrace:

- No hosted service, control plane, data plane, account, login, or code upload.
- No microVM runner fleet. Commands run on your existing CI runners.
- No merge engine, merge queue, function-level merge, signed merge attestations, or test-edit refusal.
- No root-in-a-VM eBPF sensor. Enterprise runners rarely grant root, so skiptrace uses fanotify through a narrow helper, with unprivileged fallbacks.

The command-list format is skiptrace's own.

### 1.2 Components

```
                 +-------------------------------------------------------------+
  skiptrace run  |  skiptrace (unprivileged, single static Go binary)          |
  ------------>  |                                                             |
                 |  config --> planner --> runner --> recorder --> store       |
                 |               |           |           ^         (local dir  |
                 |               v           v           |          or HTTP)   |
                 |           hasher     observer API ----+                     |
                 +-----------------------------|-------------------------------+
                                               | one of:
           +-----------------------------------+---------------------------------+
           |                                   |                                 |
  skiptrace-observer (fanotify)        strace -f --seccomp-bpf
  helper, cap_sys_admin+ep,            (no capability)
  inode marks on the repo tree
```

| Component | Package | Role |
|---|---|---|
| CLI | `internal/cli` | Parses flags, loads config, calls the engine, sets the exit code. |
| Config | `internal/config` | Loads the config (section 4.5), validates it, computes the config digest. |
| Planner | `internal/plan` | For each command, finds a matching passing record or decides to run. Produces a plan with one reason per command. |
| Runner | `internal/runner` | Starts commands under an observer, in a new process group, with skiptrace as child subreaper. Kills leftover processes. Captures exit status, duration, and logs. |
| Observer | `internal/observe/...` | v1 backends: `fanotify-helper` and `strace`. |
| Recorder | `internal/record` | Turns events into a `Record`: classifies paths, applies the conservative rules in section 3.6, hashes inputs, decides completeness. |
| Hasher | `internal/hash` | SHA-256 content hashing, directory listing hashes, and a local stat cache. |
| Store | `internal/store` | Immutable, content-addressed record files. Backends: local directory and plain HTTP (`GET` and `PUT`, works with an Artifactory generic repository). |
| Language support | `internal/strategy`, `internal/expand`, `internal/golang`, `internal/python`, `internal/java`, `internal/node` | One strategy per language. `internal/expand` is the factory (`BuiltinFactory`). Toolchain fingerprints and always-inputs live in `internal/record` and `internal/envkey`. |
| Doctor | `internal/doctor` | Probes the kernel, capabilities, sysctls, seccomp, and LSMs. Reports which observers work. |
| Helper | `cmd/skiptrace-observer` | The only privileged part. Inode-marks the repository tree (`FAN_MARK_ADD`, including `FAN_EVENT_ON_CHILD` on directories) and streams attributed events to the parent. Not `FAN_MARK_MOUNT`. |

### 1.3 Lifecycle of one `skiptrace run`

1. Load config (section 4.5). Resolve the repository root: `git rev-parse --show-toplevel` if `git` exists, else the nearest parent directory that holds a config file from the section 4.5 search list or `.skiptrace/`.
2. Start the overhead clock (section 1.5). Do not probe the observer yet.
3. Open the store (section 3.15). Merge any `--store-import` directories.
4. Resolve the command list from the explicit tests file named by config `tests`. With no config file, that file is the one of `tests.yaml`, `tests.yml`, and `tests.json` that exists. The factory in `internal/expand` gives each command to the first language strategy that owns it (sections 6.1–6.4). A command that selects more than one unit becomes one command per unit. Go expansion adds `-count=1` when the configured argv has no `-count`. A single unit, an unknown flag, or a build file the strategy does not fully understand is left as written. Jest and Vitest (section 6.6) and Maven `test` (section 6.3) stay one process and select tests inside it. A parent name that matches `always_skip` is not expanded.
5. Apply `always_run` and `always_skip` (section 4.5.1).
6. Plan, under the budget. For each command that might still skip, compute the command key (section 3.3) and look up candidate records. Evaluate each candidate's inputs against the current tree, rehashing only paths whose stat-cache entry is stale or that `git` reports as changed since the last plan snapshot (section 3.15.2). Mark the command `skip` or `run` with a reason. Stop hashing a command's remaining inputs once it is `run`.
7. If the budget is exceeded, every remaining command runs, and commands already marked `skip` run too (reason `overhead_budget`). A budget miss never produces a skip.
8. If at least one command must run, select the observer: the `--observer` flag, else config, else `auto` (section 2.6). `auto` is the helper, else strace, else the command runs and nothing is stored. Then run every `run` command under it.
9. For each finished command, build a record. Write it only if the observation is complete and the store is writable. `always_skip` commands write no record.
10. Write the report (text, JSON, or JUnit), including prepare time, budget, and saved time. Exit with the code from section 4.4.

### 1.4 Non-goals for v1

- Selecting one function inside a source file by coverage. Sections 6.1–6.6 select packages, files, projects, and Maven tests. Entity-level tracking is section 6.5 and is not in this release. There is no `skiptrace expand` subcommand.
- Entity-level dependencies. Section 6.5 specifies them as later work.
- macOS and Windows.
- Remote execution, sharding across machines, or a server process.

### 1.5 Overhead budget

The guarantee is fail-open. skiptrace cannot prove in advance that planning is cheaper than the tests, because a tree of many large files can cost more to hash than a suite of tiny tests. So it measures preparation, compares it with a budget taken from the tests themselves, and if preparation would exceed the budget it abandons skipping and runs every command. A slow planner then costs at most the budget, and the tests still run.

Preparation is everything before the first test command starts, plus any planning that continues after that: config load, explicit tests file load (no auto-discovery in v1), store open and record listing, input hashing, and the observer probe when at least one command must run. It does not include the tests themselves. It is **not** a test-command timeout and not the helper `flush_timeout` or runner `kill_grace`.

**Large repositories:** the default `max_prepare` of `5s` may be too tight when planning hashes many inputs. Raise `overhead.max_prepare` in the config file (for example `30s`) and, if needed, `overhead.max_ratio`. Example:

```yaml
overhead:
  max_prepare: 30s
  max_ratio: 0.30
  on_exceed: run-all
```

```
T_full = sum of the newest passing record's duration_ms
         for every selected command that is not always_skip.
         Commands with no duration are unknown.
if known_durations >= ceil(0.5 * number of those commands):
    budget = min(overhead.max_prepare, overhead.max_ratio * T_full)
else:
    budget = overhead.max_prepare
```

Defaults: `overhead.max_prepare` is `"5s"`. `overhead.max_ratio` is `0.30`. `overhead.on_exceed` is `"run-all"`.

Rules:

- The clock starts at process start. skiptrace checks it after config load, after each command is planned, and before starting the observer.
- On exceed, every selected command that is not `always_skip` gets decision `run` and reason `overhead_budget`. Skips already planned are revoked. Commands that run under a complete observation may still be recorded, so the next run has durations and a real `T_full`.
- v1 CLI flags on `skiptrace run` and `skiptrace record`: `--overhead-budget DUR` overrides `max_prepare`; `--no-overhead-budget` turns the cap off (default stays on).
- Language expansion (sections 6.1–6.4) runs during preparation and counts toward this budget. It walks the tree or reads the build file. It does not run pytest, Maven, or Gradle. `go list` is the exception, because Go packages are not a directory walk.
- The observer is not started unless a command must run. A run that skips everything does not start fanotify, strace, or the helper, and does not pay their setup cost.
- The JSON report adds `prepare_ms`, `budget_ms`, and `overhead_exceeded`, and keeps `saved_ms`. The text summary adds a line such as `prepare 0.4s / budget 5.0s`.
- The budget does not cap observer overhead while tests run. That remains the section 8.6 target (fanotify-helper at most 10 percent of test wall time). v1 does not abort a command to save observer time. Stopping the observer mid-command would make the record incomplete, and the command would run next time anyway.

`max_prepare` is the hard cap for a cold or unknown suite, so hashing a large tree cannot run for minutes before tiny tests would have finished.

**Q23 closed:** default `5s` preparation cap, configurable in the config file and via `--overhead-budget`; large repos may raise it. Fail-open `run-all` on exceed.

---

## 2. Instrumentation approach for Linux

### 2.1 Requirements for an observer

An observer must report, for the whole process tree of a command:

- Every file opened for reading or execution.
- Every directory listed (`getdents64`).
- Every file created, written, renamed, or deleted.
- Every program executed.
- Network connections. In v1 only strace can see these. fanotify cannot. There is no preload observer.
- Lookups of paths that do not exist (negative lookups), and `stat`-only checks.

It must also tell skiptrace when its view is incomplete: a lost event, an untraceable process, an unsupported syscall.

### 2.2 Options compared

Kernel versions come from the man pages listed in appendix B unless marked otherwise. v1 ships only the privileged helper and strace. The other columns are not v1 observers.

| Property | fanotify, privileged helper | fanotify, unprivileged (not v1) | strace (ptrace) | `LD_PRELOAD` (not v1) | eBPF (not chosen) | seccomp user notification (not chosen for v1) |
|---|---|---|---|---|---|---|
| Kernel | Mount marks: any fanotify kernel (2.6.37+). `FAN_MARK_FILESYSTEM`: 4.20. `FAN_OPEN_EXEC`: 5.0. `FAN_REPORT_PIDFD`: 5.15 and 5.10.220. | 5.13, and 5.10.220. `FAN_REPORT_DFID_NAME` needs 5.9. | Any. `PTRACE_O_TRACESECCOMP`: 3.5. Correct seccomp re-check after the tracer: 4.8. | Any. | `CAP_BPF` and `CAP_PERFMON`: 5.8. BPF LSM: 5.7 (unverified). | 5.0. `SECCOMP_USER_NOTIF_FLAG_CONTINUE`: 5.5. |
| Privilege | `CAP_SYS_ADMIN` for `FAN_MARK_MOUNT`, `FAN_MARK_FILESYSTEM`, `FAN_UNLIMITED_QUEUE`, and the event PID. | None. | None to trace your own child, if Yama allows it. | None. | `CAP_BPF` plus `CAP_PERFMON`, or `CAP_SYS_ADMIN`. | None. Needs `no_new_privs`. |
| Scoped to the process tree | No. Marks cover a mount or filesystem for every process. skiptrace filters by PID afterwards. | No. Inode marks cover every process. Events carry no PID for other processes. | Yes, exactly the traced tree. | Yes, processes that load the shim. | Filter in the kernel by cgroup or PID. | Yes. Every descendant inherits the filter. |
| Opens and execs | Yes | Yes, inside marked directories only. | Yes | Yes, for libc calls. | Yes | Yes |
| Directory listings | Yes. `FAN_ACCESS` with `FAN_ONDIR` on readdir (works since 3.16). | Yes, inside marked directories. | Yes | Yes (`opendir`) | Yes | Yes |
| Negative lookups and `stat` | No | No | Yes | Yes, for libc calls. | Yes | Yes |
| Go static binaries | Yes (kernel side) | Yes | Yes | No. Go makes raw syscalls. | Yes | Yes |
| Network | No | No | Yes | Partial | Yes | Yes |
| Overhead | Low. The kernel queues events. | Low | High: two stops per traced syscall. `--seccomp-bpf` lowers it. | Low | Low | Medium |
| Dependencies | `golang.org/x/sys/unix` | `golang.org/x/sys/unix` | The `strace` binary | A C shared library | A BPF loader (for example `github.com/cilium/ebpf`) and compiled BPF objects | `golang.org/x/sys/unix` |
| Default Docker seccomp profile | Blocked unless the container has `CAP_SYS_ADMIN`. | Blocked: the profile allows `fanotify_init` only with `CAP_SYS_ADMIN`. | Allowed on kernel 4.8+. | Allowed | Blocked unless `CAP_BPF` or `CAP_SYS_ADMIN`. | Allowed (`seccomp` is in the allow list). |

### 2.3 Primary: fanotify

fanotify is the primary observer (decision L2). Its event path runs in the kernel, so it sees Go, Python, and Java the same way and costs little per event. It has three real limits. Each limit below comes with the way skiptrace stays correct despite it.

| Limit | Effect | How skiptrace stays correct |
|---|---|---|
| No process-subtree filter. Marks apply to a mount, a filesystem, or an inode, for every process on the host. | Events from unrelated processes arrive mixed with the command's events. | Privileged mode filters by PID ancestry (section 2.3.3) and counts unknown PIDs as the command's (over-approximation). Unprivileged mode runs one command at a time and attributes every event to it. |
| Mount marks, filesystem marks, and the event PID need `CAP_SYS_ADMIN`. | The main binary cannot use them. | A separate helper, `skiptrace-observer`, holds `CAP_SYS_ADMIN` as a file capability and does nothing else (section 2.3.2). |
| No events for `stat`, `access`, `readlink`, or failed opens. | Negative lookups and existence checks are invisible. A new `conftest.py` in a parent directory, or a deleted file that a test only checked with `os.Stat`, goes unseen. | Conservative rules in section 3.6: listing shadows on every ancestor directory, a repository symlink inventory, always-inputs for build files, and the `.pyc` mapping. A strace fidelity audit (section 8.4) measures what remains. |

Two smaller limits:

- A mount mark sees only accesses made through that mount (fanotify(7), BUGS). A bind mount of the same files elsewhere is a separate mount. The helper marks every mount that holds a watched zone.
- The queue can overflow. A `FAN_Q_OVERFLOW` event means events were lost. The record becomes incomplete and is not written.

#### 2.3.1 fanotify modes

v1 has one fanotify mode. `fanotify-user` is not a v1 observer and is not a skip path (section 10).

| Mode | Config name | When used |
|---|---|---|
| Privileged helper | `fanotify-helper` | `skiptrace-observer` is installed with `cap_sys_admin+ep` and the kernel has fanotify. |

#### 2.3.2 Privileged helper (`skiptrace-observer`)

The helper is a separate static Go binary with one small, auditable job. It is not the main binary with extra capabilities.

Installation: `/usr/libexec/skiptrace/skiptrace-observer`, owner `root:skiptrace`, mode `0750`, file capability `cap_sys_admin+ep` (set with `setcap`). Only members of group `skiptrace` can run it. Section 5.5 covers packaging.

The helper makes these calls:

```
fd = fanotify_init(FAN_CLASS_NOTIF | FAN_CLOEXEC | FAN_NONBLOCK | FAN_UNLIMITED_QUEUE,
                   O_RDONLY | O_LARGEFILE | O_CLOEXEC)
for each existing path P under the repository (inode mark, not FAN_MARK_MOUNT):
    mask = FAN_OPEN | FAN_ACCESS | FAN_OPEN_EXEC | FAN_ONDIR
    if P is a directory:
        mask |= FAN_EVENT_ON_CHILD
    fanotify_mark(fd, FAN_MARK_ADD, mask, AT_FDCWD, P)
```

Notes on these calls:

- The helper uses file-descriptor mode, not FID mode. Each event carries an open file descriptor. The helper calls `readlink("/proc/self/fd/N")` to get the path, then closes the descriptor. It never reads file contents. This avoids `open_by_handle_at`, so the helper does not need `CAP_DAC_READ_SEARCH`.
- The kernel does not check whether the listener may read the file before it passes the descriptor (fanotify(7), BUGS). This is why the helper never reads through the descriptor and never passes it on.
- Marks are inode marks on the repository tree. `FAN_MARK_MOUNT` and `FAN_MARK_FILESYSTEM` are not v1 (section 10).
- `FAN_EVENT_ON_CHILD` is set on every directory mark. Without it, a file created after the walk can be opened and never appear in the event stream while the run still looks complete. The flag covers immediate children of directories that were marked. A path outside the repository, including a sibling such as `/repo-other` when the root is `/repo`, is not a repository event.
- Without `FAN_UNLIMITED_QUEUE`, the queue limit is `/proc/sys/fs/fanotify/max_queued_events`. Before 5.13 the limit was a fixed 16384 events. If `fanotify_init` with `FAN_UNLIMITED_QUEUE` fails, the helper retries without that flag. If init or mark fails, the child still runs and the observation is incomplete.

The watch set is the repository tree that exists when the command starts. The helper does not mark the whole mount.

Security controls in the helper:

1. It reports events only for processes whose real UID equals the caller's real UID (from `/proc/<pid>/status`). It cannot watch another user's file access.
2. It rejects any mount outside the caller's allowed roots: the repository root, the caller's home directory, and `allowed_roots` in `/etc/skiptrace/observer.json`. An administrator owns that file.
3. It drops every capability except `CAP_SYS_ADMIN` at start, and clears `CAP_SYS_ADMIN` from its effective, permitted, and inheritable sets after `fanotify_init` and the marks. It sets `PR_SET_NO_NEW_PRIVS`.
4. It writes one audit line to stderr and to syslog (`LOG_AUTHPRIV`) at start and at stop (section 7.10).
5. It exits when its stdin closes, so it cannot outlive the parent.

#### 2.3.3 Attributing events to a command (privileged mode)

The kernel does not filter by process tree, so the helper filters after the fact.

1. The main binary sets `PR_SET_CHILD_SUBREAPER` on itself. Orphaned descendants reparent to it, not to PID 1, so ancestry chains stay intact.
2. The main binary sends the helper the root PID of each running command (`add_root` and `remove_root` messages).
3. For each event, the helper reads the event PID. With `FAN_REPORT_PIDFD`, it keeps the pidfd open until it has resolved ancestry, so PID reuse cannot confuse it.
4. The helper walks the `ppid` field of `/proc/<pid>/stat` up to a known root, PID 1, or the main binary.

| Ancestry result | Attribution |
|---|---|
| Reaches root R | The event belongs to command R. |
| Reaches PID 1 or the main binary without meeting a root, and every step was readable | Dropped as unrelated. |
| A step is unreadable, or the process exited before the walk | Attributed to every command that was running at that moment. Safe over-approximation. |
| The event PID is the helper's or the main binary's | Dropped. The hasher's own reads are not inputs. |

#### 2.3.4 Helper protocol

The main binary starts the helper with pipes. Messages are newline-delimited JSON.

```go
// internal/observe/fanotify/proto.go
type HelperRequest struct { // first line on stdin
	Version  int      `json:"v"`         // protocol version, 1
	Mounts   []string `json:"mounts"`    // absolute mount points to mark
	MarkKind string   `json:"mark_kind"` // "mount" or "filesystem"
	SelfPIDs []int    `json:"self_pids"` // PIDs whose events are dropped
}

type HelperControl struct { // later lines on stdin
	Op  string `json:"op"`  // "add_root", "remove_root", "flush"
	PID int    `json:"pid"`
	Seq uint64 `json:"seq"` // echoed in the "flushed" event
}

type HelperEvent struct { // lines on stdout
	Kind  string `json:"k"`           // "open", "exec", "access", "dir", "close_write", "modify", "overflow", "flushed", "ready", "error"
	Path  string `json:"p,omitempty"` // absolute path from readlink
	PID   int    `json:"pid,omitempty"`
	Roots []int  `json:"r,omitempty"` // command root PIDs this event belongs to
	Seq   uint64 `json:"seq,omitempty"`
	Err   string `json:"e,omitempty"`
}
```

The helper writes `{"k":"ready"}` after the marks are in place. The main binary starts no command before `ready`.

End of command: after the command's process tree has exited and been reaped, the main binary sends `{"op":"flush","seq":N}`. The helper drains the queue until `read` returns `EAGAIN`, then writes `{"k":"flushed","seq":N}`. Only then does the recorder close the command's event set. If `flushed` does not arrive within `observer.flush_timeout` (default 5 s), the record is incomplete.

A path from `readlink` that ends in ` (deleted)` is recorded as deleted during the run (rule R9).

#### 2.3.5 Unprivileged fanotify

Not in v1. Section 10 closes it. There is no `fanotify-user` observer, no FID/handle index, and no unprivileged skip path. If the privileged helper cannot mark the tree, the command runs and the observation is not stored.

### 2.4 Fallback 1: strace

strace is the fallback when fanotify is unavailable, for example inside a default Docker container. It is also the observer for the fidelity audit, because it sees negative lookups and `stat` calls that fanotify cannot.

Invocation:

```
strace -f --seccomp-bpf -qq -X raw -xx -s 65535 --decode-fds=path \
       -e trace=%file,%process,%network,getdents64,getdents,chdir,fchdir,io_uring_setup,open_by_handle_at \
       -e status=all \
       -o /proc/self/fd/3 -- <command...>
```

- `-f` follows forks. `--seccomp-bpf` makes the kernel stop the tracee only on traced syscalls, and has no effect without `-f`. If the seccomp filter cannot be set up, strace falls back to stopping on every syscall: slower, still correct.
- `-xx` prints every string in hex, so paths with any bytes parse without ambiguity. `-X raw` prints flags as numbers.
- Output goes to file descriptor 3, a pipe read by `internal/observe/strace`.
- strace 5.3 or later is assumed for `--seccomp-bpf` (appendix C). `doctor` probes the flag rather than trusting the version.

Requirements:

- No capability to trace a child that strace starts itself.
- Yama `ptrace_scope` 0 or 1. Value 1 allows tracing descendants. Value 2 needs `CAP_SYS_PTRACE`. Value 3 forbids all tracing and cannot be changed back.
- In containers, the default Docker profile allows `ptrace` on kernel 4.8+.
- The SELinux `deny_ptrace` boolean, or an AppArmor profile that denies `ptrace`, blocks this observer.
- A command that itself uses ptrace (a debugger test, `delve`) fails under strace. Mark such commands `"observer": "none"`. They always run.

The parser tracks the current directory per PID and resolves `dirfd`-relative paths from `--decode-fds=path` output. An unparseable line makes the record incomplete.

### 2.5 `LD_PRELOAD`

Not in v1. Section 10 closes it. There is no preload shim, no embedded library, and no `LD_PRELOAD` skip path.

### 2.6 Observer selection

`--observer auto` (the default) picks the first observer whose probe passes:

1. `fanotify-helper`: the helper is installed and `skiptrace-observer --probe` succeeds (init plus an inode mark on the repository).
2. `strace`: `strace` is in `PATH` (or `observer.strace_path`), and a probe trace of `/bin/true` with `--seccomp-bpf` succeeds.
3. Otherwise every command runs and no record is written.

`fanotify-user` and `LD_PRELOAD` are not choices. `fake` exists only in tests built with `-tags skiptrace_fake`; production `Select("fake")` is an incomplete observer and the CLI help does not list it.

There is no `--require-observer` flag in v1. `skiptrace doctor` exits 3 when no observer works.

### 2.7 Options not chosen

- eBPF. With root it would be the strongest observer: kernel-side filtering by cgroup, negative lookups, low overhead. It needs `CAP_BPF` and `CAP_PERFMON` (5.8+) or `CAP_SYS_ADMIN`. `unprivileged_bpf_disabled` set to 1 or 2 blocks `bpf()` without those capabilities. It also needs a third-party loader and compiled BPF objects. It conflicts with L2 and with a stdlib-first build. Later backend at most.
- seccomp user notification (`SECCOMP_RET_USER_NOTIF`, 5.0; `SECCOMP_USER_NOTIF_FLAG_CONTINUE`, 5.5). It is unprivileged, scoped to the process tree, and sees negative lookups and Go. It needs `no_new_privs`, which stops set-user-ID programs from gaining privilege inside tests. Reading path arguments from `/proc/<pid>/mem` passes the same ptrace access check as strace. Only one listener filter is allowed per thread (`EBUSY`). Strong candidate for a later backend. See Q14.

---

## 3. Data model for the dependency map

### 3.1 Terms

- Command: a named entry in config (name, argv, working directory, environment rules).
- Command key: a SHA-256 digest that identifies a command definition (section 3.3).
- Record: one observed run of a command. It holds the inputs, their values, the result, and metadata.
- Input: one fact the command depended on: a file's content, a missing path, a directory listing, the repository symlink inventory, or a fingerprint.
- Zone: a class of paths with its own rule (`repo`, `deps`, `toolchain`, `system`, `buildcache`, `ephemeral`, `output`).

### 3.2 Hashing

- Algorithm: SHA-256 (`crypto/sha256`), written as `sha256:<64 lowercase hex>`.
- File content: SHA-256 of the raw bytes, no header.
- File mode: the input stores `f644` or `f755` (executable bit only). A `chmod +x` changes the input.
- Directory listing: SHA-256 over the entries sorted by name, each written as `type 0x00 name 0x00 target 0x00`. `type` is `f`, `d`, `l`, or `o` (other). `target` is the `readlink` value for symlinks and empty otherwise. Entries that match `ignore` globs are left out.
- Missing path: the value `absent`.
- Not a regular file: `special:fifo`, `special:socket`, `special:char`, `special:block`. Reads of `/dev/null`, `/dev/zero`, `/dev/urandom`, `/dev/random`, `/dev/tty`, `/dev/ptmx`, and `/dev/pts/*` are ignored. Any other device read makes the record incomplete.

Stat cache (local only, never shared): `.skiptrace/cache/statcache.v1.json`, a map from absolute path to `{dev, ino, size, mtime_ns, ctime_ns, mode, hash}`. skiptrace reuses a cached hash only if all six stat fields match and `mtime_ns` is at least 2 seconds older than the time the cache entry was written (the same racy-timestamp guard git uses for its index). Otherwise it rehashes.

### 3.3 Command key

```go
// internal/model/key.go
type KeyMaterial struct {
	Schema      int               `json:"schema"`       // model schema, 1
	Name        string            `json:"name"`
	Argv        []string          `json:"argv"`
	Cwd         string            `json:"cwd"`          // repository-relative, "/" separators, "." for root
	Env         map[string]string `json:"env"`          // variable name -> "sha256:..." or "hmac:..." (section 3.5)
	ObserverSem int               `json:"observer_sem"` // observation semantics version (section 3.13)
	Platform    string            `json:"platform"`     // "linux/amd64" or "linux/arm64"
}
```

`CommandKey = sha256(canonical JSON of KeyMaterial)`. Canonical JSON: `encoding/json` with map keys sorted (the default for maps), `SetEscapeHTML(false)`, no trailing newline.

The key does not include the commit SHA, branch, or time. A record matches on any branch that has the same input values. Section 3.15 is how that works when the developer switches branches.

### 3.4 Path normalization and zones

The recorder cleans every observed absolute path (`filepath.Clean`) and resolves symlinks in the directory part only (`filepath.EvalSymlinks` on the parent). The final element keeps its own name, so rule R4 can see a symlink change. Then it assigns a zone by the longest matching root:

| Zone | Default roots | Stored path form | Rule |
|---|---|---|---|
| `output` | `outputs` globs, plus files the command created or wrote (R9) | not stored | Ignored as inputs. |
| `ephemeral` | `/proc`, `/sys`, `/dev` (except the device rule in 3.2), `/run`, `/tmp`, `$TMPDIR`, `/var/tmp`, `$XDG_RUNTIME_DIR` | not stored | Ignored. |
| `buildcache` | `GOCACHE`, `~/.gradle/caches/build-cache-*`, `**/__pycache__/**` (see R5) | not stored | Ignored. The toolchain keys these caches by inputs it also reads. |
| `repo` | repository root | `repo:<relative path>` | Content hashed. Shadow rule R3 applies. |
| `deps` | `GOMODCACHE`, `~/.m2/repository`, `~/.gradle/caches/modules-2`, the active Python's `site-packages` and `dist-packages` | `deps:<root id>/<relative path>` | Content hashed when the helper or strace observes the open. |
| `toolchain` | `GOROOT`, `JAVA_HOME`, the active Python's `sys.base_prefix` | `tool:<root id>/<relative path>` | Content hashed if observed, plus the toolchain fingerprint, always. |
| `system` | everything else | `sys:<absolute path>` | Content hashed. |

Root IDs (`goroot`, `javahome`, `pybase`, `gomodcache`, `m2`, `gradle`, `site0`, `site1`, and so on) make records portable between runners that install toolchains in different directories. skiptrace discovers the real roots at run start (`go env GOROOT GOMODCACHE GOCACHE`; `python3 -c` printing `sys.base_prefix` and `site.getsitepackages()`; `$JAVA_HOME` or `java -XshowSettings:properties -version`). It stores them in the record's `roots` map for debugging only.

Fingerprints are inputs of kind `fingerprint`:

| Fingerprint | Value hashed |
|---|---|
| `go` | `go version` output and `go env GOOS GOARCH GOAMD64 GOARM64 CGO_ENABLED GOFLAGS GOEXPERIMENT` |
| `python` | `sys.version`, `sys.implementation.cache_tag`, `sys.platform`, and the sorted `name==version` list of installed distributions from `importlib.metadata` |
| `java` | `java -version` output (stderr) and the `java.vendor` and `java.vm.version` properties |
| `deps:gomodcache` | content of every `go.sum` in the module (the Go command checks module downloads against `go.sum`) |
| `deps:m2` | hashes of all `pom.xml` and Gradle build files, plus the hash of every `*-SNAPSHOT*.jar` under `~/.m2/repository` and `~/.gradle/caches/modules-2` whose group directory matches a dependency declared in those files |
| `system` | `/etc/os-release` content and `uname -r` |

A fingerprint command that fails makes the record incomplete for every command that needs that fingerprint.

### 3.5 Environment

A child process reads its environment from memory. No observer sees which variables it read. So the environment goes into the command key.

Default mode `all-minus-denylist`: every variable counts, except names that match the built-in denylist or `env.exclude` globs.

Built-in denylist (volatile in CI, never meant to affect results):

```
GITHUB_RUN_ID GITHUB_RUN_NUMBER GITHUB_RUN_ATTEMPT GITHUB_JOB GITHUB_SHA GITHUB_REF GITHUB_REF_NAME
GITHUB_REF_PROTECTED GITHUB_REF_TYPE GITHUB_HEAD_REF GITHUB_BASE_REF GITHUB_EVENT_NAME GITHUB_EVENT_PATH GITHUB_OUTPUT
GITHUB_ENV GITHUB_PATH GITHUB_STEP_SUMMARY GITHUB_STATE GITHUB_ARTIFACTS GITHUB_ARTIFACTS_LIST GITHUB_TOKEN GITHUB_ACTION GITHUB_ACTION_REF
GITHUB_ACTION_REPOSITORY GITHUB_ACTION_PATH GITHUB_ACTOR GITHUB_ACTOR_ID GITHUB_TRIGGERING_ACTOR
GITHUB_WORKFLOW GITHUB_WORKFLOW_REF GITHUB_WORKFLOW_SHA GITHUB_RETENTION_DAYS
ACTIONS_* RUNNER_* INVOCATION_ID JOURNAL_STREAM SSH_AUTH_SOCK SSH_CLIENT SSH_CONNECTION SSH_TTY
HOSTNAME PWD OLDPWD SHLVL _ TERM TERM_PROGRAM COLORTERM DISPLAY WINDOWID XDG_SESSION_ID
BUILD_ID BUILD_NUMBER BUILD_URL BUILD_TAG JOB_URL EXECUTOR_NUMBER NODE_NAME WORKSPACE RUN_DISPLAY_URL
CI_JOB_ID CI_JOB_URL CI_JOB_TOKEN CI_PIPELINE_ID CI_PIPELINE_IID CI_PIPELINE_URL CI_COMMIT_SHA
CI_COMMIT_SHORT_SHA CI_COMMIT_REF_NAME CI_COMMIT_BRANCH
SKIPTRACE_*
```

skiptrace never stores values. For most variables the key holds `sha256(name "=" value)`. Variables that match `env.redact` globs (default `*TOKEN*`, `*SECRET*`, `*PASSWORD*`, `*PASSWD*`, `*_KEY`, `*CREDENTIAL*`) are stored as `hmac:` plus HMAC-SHA-256 under the store's `env_hmac_key` (section 3.8), so a low-entropy secret cannot be guessed from a shared record by hashing candidates. The key itself is shared only with readers of that store.

The alternative mode `allowlist` counts only `env.include` globs. It raises the skip rate and risks a wrong skip when an unlisted variable matters. See Q3.

### 3.6 Conservative rules

The recorder applies these rules to turn raw events into inputs. Each rule covers a gap in what an observer sees. All observers apply the same rules, so records from different observers compare the same way.

| Rule | Statement | Gap it covers |
|---|---|---|
| R1 content | Every file opened for read or exec in zone `repo`, `deps`, `toolchain`, or `system` becomes a `file` input with its content hash. | Base case. |
| R2 listing | Every directory with a readdir event becomes a `dir` input with its listing hash. | Globs, `os.ReadDir`, `pkgutil`, test discovery. |
| R3 shadow | For every `repo` input, every ancestor directory up to and including the repository root becomes a `dir` input (listing hash), unless the directory matches `shadow.ignore` globs. | Negative lookups and `stat`-only checks on files added to or removed from those directories, such as a new `conftest.py`, `go.work`, `__init__.py`, or `.python-version`. Over-approximates: any new file in such a directory reruns the command. |
| R4 symlinks | Every record holds one `symlinks` input: the hash of every symlink in the repository zone (path and target), from one walk at run end. | A symlink retargeted to another file. fanotify reports only the final path. |
| R5 pyc | A read of `D/__pycache__/M.<tag>[.opt-N].pyc` adds `repo:D/M.py` as a `file` input. The `.pyc` itself is zone `buildcache`. | Python opens only the `.pyc` when the source's `stat` data matches, so a source edit with an unchanged `.pyc` would go unseen. |
| R6 fingerprints | Every record holds the fingerprints for the languages in the command's `lang` list, plus `system`. | Toolchain and dependency changes outside observed paths. |
| R7 always-inputs | Files that match `inputs.always` (language defaults in section 6) are hashed and added even if not observed. Missing ones get `absent`. | Build files that tools may only `stat`. |
| R8 explicit inputs | Paths and globs in the command's `inputs` list are added. A glob adds a listing of the matched set plus each file's content. | Inputs no observer sees: a schema loaded through a service, an image digest file. |
| R9 writes | After the command exits, the recorder `lstat`s every observed input. If its `ctime` is at or after the command start, or `readlink` reported ` (deleted)`, or a `close_write` or `modify` event arrived for it: drop it if it matches `outputs`; drop it as an output if the command created it (it was absent at start per the stat cache, or its first event was a write); otherwise the record is incomplete (`read_write_input`). | The content hashed at run end may differ from the content the command read. |
| R10 external change | If a `repo` input changed during the run and no write event from the command explains it, the record is incomplete (`concurrent_modification`). | Another process editing the tree mid-run. |
| R11 network | Under strace, a `connect` to a non-loopback address, or to a Unix socket outside the command's own temporary files, sets `network_used`. Such a record is not stored unless the endpoint matches `network.allow`. fanotify cannot see sockets. There is no preload observer in v1. | Results that depend on external services. See Q4. |
| R12 incomplete events | Queue overflow, an unresolved relative path, an unparseable strace line, an `io_uring_setup` with `IORING_SETUP_SQPOLL` (or a setup whose flags could not be read), or a pid that cannot be attributed: the record is incomplete and is not stored. An `io_uring_setup` without `IORING_SETUP_SQPOLL` is libuv's epoll ring; file opens from that process still appear as `openat`. | Unknown inputs. |

`skiptrace expand` writes `"network": "none"` for generated commands only when `--offline` is passed.

### 3.7 Record format

```go
// internal/model/record.go
type Record struct {
	Schema      int               `json:"schema"`        // 1
	ID          string            `json:"id"`            // sha256 of the canonical record with ID="" and Signature=nil
	CommandKey  string            `json:"command_key"`
	CommandName string            `json:"command_name"`
	Key         KeyMaterial       `json:"key"`           // for explain; env values are hashes
	Observer    ObserverInfo      `json:"observer"`
	Result      Result            `json:"result"`
	Inputs      []Input           `json:"inputs"`        // sorted by (Kind, Path), no duplicates
	Roots       map[string]string `json:"roots"`         // root id -> absolute path on the recording runner
	CreatedAt   time.Time         `json:"created_at"`    // UTC, RFC 3339
	Tool        string            `json:"tool"`          // skiptrace version, "v1.0.0"
	Signature   *Signature        `json:"sig,omitempty"`
}

type ObserverInfo struct {
	Kind      string `json:"kind"`      // "fanotify-helper" or "strace"
	Kernel    string `json:"kernel"`    // uname -r
	Semantics int    `json:"semantics"` // equals KeyMaterial.ObserverSem
	Complete  bool   `json:"complete"`  // always true in stored records
}

type Result struct {
	Status     string `json:"status"`     // "pass" or "fail"
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	Flaky      bool   `json:"flaky"`
	LogDigest  string `json:"log_digest"` // sha256 of combined stdout and stderr
}

type Input struct {
	Kind  string `json:"k"`           // "file", "absent", "dir", "symlinks", "fingerprint", "special"
	Path  string `json:"p"`           // normalized path (section 3.4) or fingerprint name
	Value string `json:"v"`           // "sha256:...", "absent", "special:fifo"
	Mode  string `json:"m,omitempty"` // "f644" or "f755" for files
}

type Signature struct {
	KeyID string `json:"kid"` // first 16 hex characters of sha256(public key)
	Alg   string `json:"alg"` // "ed25519"
	Sig   string `json:"sig"` // base64 of ed25519.Sign(priv, canonical record with Signature=nil)
}
```

skiptrace stores only complete records with status `pass` or `fail`. It does not store timed-out or killed runs. `fail` records exist for flaky detection and `explain`. They never cause a skip (Q8).

### 3.8 Store layout

Local store root, first match:

1. `--store`
2. `SKIPTRACE_STORE`
3. config `store.url` when it is set
4. `.skiptrace/store` if that directory already exists (in-tree, current behavior)
5. otherwise the shared per-repository directory outside the worktree (section 3.15.1)

CI examples keep using `.skiptrace/store` in the workspace so `actions/cache` has a stable path. Developers do not need a `.gitignore` entry unless they create `.skiptrace/` in the worktree. If they do, add `.skiptrace/store/`, `.skiptrace/cache/`, and `.skiptrace/logs/` to `.gitignore`. Never commit the store. A committed store would change on every branch and could make another branch's records disappear from the worktree.

```
<store>/
  v1/
    meta.json                         {"schema":1,"created_at":"...","env_hmac_key":"<base64, 32 bytes>"}
    records/<key[0:2]>/<key>/<created_at_unix_ms>-<id[0:16]>.json.gz
    index/<key[0:2]>/<key>.json       HTTP backend only (section 3.10)
```

- Records are gzip-compressed JSON (`compress/gzip`).
- Records are immutable. A writer writes `<name>.tmp.<pid>.<random>`, calls `fsync`, then renames it into place. A rename within one directory is atomic on POSIX filesystems. No locks are needed, because names never collide and nothing is rewritten.
- `meta.json` is created once with `O_CREAT|O_EXCL`. If two writers race, the loser reads the winner's file.
- Merging two stores is a union of files. `cp -rn`, `rsync --ignore-existing`, and an `actions/cache` restore all work. The `env_hmac_key` of the first store wins, and records hashed under another key simply do not match (safe).
- Readers skip files they cannot parse and files with an unknown `schema`, and log a warning.

### 3.9 Local store format: JSON files, not SQLite

Decision L4 allows JSON or SQLite. Recommendation: the JSON-file layout above for both local and CI use. No SQLite in v1.

- Standard library only. SQLite needs cgo (`github.com/mattn/go-sqlite3`) or a large pure-Go port (`modernc.org/sqlite`). cgo breaks the static single binary.
- Immutable files merge by copying, which is how CI caches and artifacts work. A SQLite file would need a merge step and cross-process locking.
- A typical record is 5 KB to 200 KB compressed. A lookup reads only the directory of one command key, which is small next to running a test.
- `skiptrace store export --sqlite` can come later for ad-hoc analysis.

### 3.10 HTTP store backend

`--store https://artifactory.example.internal/artifactory/skiptrace-store/<repo>` uses plain HTTP:

- `GET <base>/v1/index/<key[0:2]>/<key>.json` returns `{"records":["<file name>", ...]}`, newest last. `404` means no records.
- `GET` and `PUT` of `<base>/v1/records/...` follow the local layout.
- Write order: `PUT` the record, then read, update, and `PUT` the index. Two concurrent writers can lose an index entry. A lost entry hides a record, which lowers the skip rate and is safe.
- `meta.json` is fetched once per run. If it is missing, the first trusted writer creates it.
- Auth: `SKIPTRACE_STORE_TOKEN` as `Authorization: Bearer`, or `SKIPTRACE_STORE_USER` and `SKIPTRACE_STORE_PASSWORD` as basic auth. Artifactory accepts both. Every `PUT` sends `X-Checksum-Sha256` so Artifactory verifies the upload.
- `net/http` only. TLS trust uses the system pool plus `SKIPTRACE_CA_FILE` when set.
- Timeouts: 10 s per request, 3 retries with exponential backoff. A read failure makes the affected commands run. A write failure logs a warning, and the exit code follows the tests unless `--store-strict` is set (exit 4).

### 3.11 Lookup algorithm

```
plan(cmd):
  if alwaysSkip(cmd) and not alwaysRun(cmd):     return SKIP_NO_RECORD("always_skip")
  if alwaysRun(cmd) or cmd.always_run or cmd.observer == "none":  return RUN("always_run")
  key  := CommandKey(cmd)
  recs := store.List(key)                                   // newest first
  if anyFlaky(recs, flaky.window) and flaky.policy == "always-run": return RUN("flaky")
  recs  = filter(recs, r.Schema == 1 && r.Observer.Semantics == ObserverSem
                       && r.Observer.Complete && r.Result.Status == "pass" && !r.Result.Flaky
                       && signatureOK(r))                   // true when verification is off
  if len(recs) == 0:  return RUN("no_record")
  for r in recs[:lookup.max_candidates]:                    // default 8
      if !observerAllowed(r.Observer.Kind):  continue
      m := firstMismatch(r.Inputs)                          // current values memoized per run
      if m == nil:  return SKIP(r.ID)
      remember(r, m)                                        // for explain
  return RUN("inputs_changed", mismatchOfNewest)
```

`firstMismatch` checks inputs in this order to fail fast: `fingerprint`, `symlinks`, `absent`, `dir`, then `file` sorted by path. Each current value is computed at most once per run and shared across commands. Any error while computing a current value (permission denied, I/O error) counts as a mismatch.

`observerAllowed` accepts every observer by default. `lookup.skip_from_observers` can narrow it, for example to `["fanotify-helper","strace"]`.

### 3.12 Retention and GC

`skiptrace store gc` keeps, per command key:

- the newest `gc.keep_per_command` records (default 8), and
- the newest record for each of up to `gc.keep_input_sets` distinct input-set digests (default 8).

The input-set digest is `sha256` of the canonical JSON of the record's inputs (kind, path, value), sorted. Two runs that saw the same files with the same hashes share one slot. Repeated runs on branch A therefore do not evict the last record from branch B. Then it deletes records older than `gc.max_age` (default `720h`) that are not in those kept sets, and removes empty command directories. For HTTP stores it rewrites indexes, and deletes record objects with `DELETE` only when `--prune-remote` is given.

See Q20 and Q24.

### 3.13 Versioning

- `schema` (the record format) appears in the path (`v1/`) and in each record. An incompatible change moves to `v2/`, and old binaries keep reading `v1/`.
- `ObserverSem` is an integer constant in `internal/model`. It is bumped whenever a rule in section 3.6 or a normalization in section 3.4 changes meaning. It is part of the command key, so old records stop matching instead of matching wrongly.
- The skiptrace version is recorded for debugging only and does not affect matching.

### 3.14 Record signing

Anyone who can write a `pass` record into a shared store can make CI skip a failing test. Controls:

1. Only trusted pipelines write to the shared store (section 5.3).
2. Optional ed25519 signatures (`crypto/ed25519`). Trusted CI signs records with the private key seed in `SKIPTRACE_SIGNING_KEY` (base64). Readers verify against `store.trusted_keys` (base64 public keys in config). With `store.require_signature: true`, unsigned or badly signed records are ignored, so the command runs. See Q11.

---

### 3.15 Multiple branches and worktrees

Decision: do not isolate the store by branch, and do not put the branch name or commit SHA in the command key (section 3.3 already says this). A record is reusable on any branch whose current file contents, missing paths, and directory listings equal the recorded values. Partitioning by branch would make `git switch` throw away hits that are still valid.

What happens on `git switch` / `git checkout`:

- The working tree is the only source of truth for planning. HEAD is not. Uncommitted edits, a mixed index, and a detached HEAD are all handled the same way: hash what is on disk.
- Commands whose inputs still match a stored passing record skip. Commands whose inputs changed run and, if the observation is complete, write another record under the same command key.
- A package, module, or test directory that exists only on this branch has no record. It runs (`no_record`).
- A command that no longer exists is not planned. Its records stay until GC.
- Generated files and build outputs are `outputs` or `buildcache` and do not affect matching. A dirty `target/` from the other branch does not force tests to run.

#### 3.15.1 Store location and sharing

Default local store, when `.skiptrace/store` does not already exist and neither `--store` nor `SKIPTRACE_STORE` nor `store.url` is set:

```
${XDG_CACHE_HOME:-$HOME/.cache}/skiptrace/repos/<repo_id>/store
```

`repo_id` is `sha256` of the absolute `git rev-parse --git-common-dir` path when `git` works, else `sha256` of the absolute repository root. Cache and logs for that repository live beside it:

```
.../skiptrace/repos/<repo_id>/cache/statcache.v1.json
.../skiptrace/repos/<repo_id>/cache/plan-snapshots/<worktree_id>.json
.../skiptrace/repos/<repo_id>/cache/expand/<key>.json
.../skiptrace/repos/<repo_id>/logs/<run id>/
```

`worktree_id` is `sha256` of the absolute worktree root. Consequences:

- Switching branches in one worktree keeps the same store. Records from every branch accumulate under their command keys. Lookup still requires every input to match, so a record from the other branch cannot cause a wrong skip.
- Additional `git worktree` checkouts of the same repository share the store and the stat cache. Each worktree has its own plan snapshot, because the dirty files differ.
- Two clones of the same remote are different `git-common-dir` paths, so they do not share by default. `skiptrace store pull` or `SKIPTRACE_STORE` can point them at one directory if wanted.
- `store.scope` can be `"repo"` (default) or `"worktree"`. `"worktree"` puts the store under `.../worktrees/<worktree_id>/store` instead. Use it only when worktrees must not see each other's records. It does not partition by branch.
- There is no `store.scope: "branch"`. If a team wants that later, it would be a new question. It would lower hit rate on `git switch` and is not v1.
- CI continues to use a workspace path (`.skiptrace/store`) restored from cache or artifact. CI does not use the XDG path.

The HMAC key in `meta.json` is created once per store directory. A shared-per-repo store therefore keeps one key across branches, so records remain comparable. This does not change the known concern that the key sits in the store (section 3.5). It also does not make that concern worse than an in-tree store.

#### 3.15.2 Plan snapshot

After a successful plan, skiptrace writes a snapshot for this worktree: HEAD, the changed-path set, and the content hash of every `repo:` path and directory listing that planning actually computed. The changed-path set is `git diff --name-only HEAD` plus untracked and unstaged paths from `git status --porcelain=v2 -z`. Ignored files are left out unless they matched a recorded input.

On the next plan, if `git` works:

1. Compute the current changed-path set the same way.
2. Take the union of the current set, the previous snapshot's set, and every path that is in one set and not the other. A file that went back to HEAD still needs its HEAD content hashed once.
3. Add every ancestor directory of those paths (rule R3).
4. Rehash only that set, still subject to the stat cache. Every other recorded input reuses the snapshot hash if the stat cache still agrees. If the stat cache misses, rehash that path.
5. If `git` fails, the repository is not a git repository, or the snapshot is missing or from a different `repo_id`, fall back to the stat cache alone and rehash whatever is stale.

The snapshot is a performance index. It is never a reason to skip. A mismatch between snapshot and stat cache means rehash. Any error means rehash.

See Q24.

## 4. CLI interface and commands

**v1 implemented commands:** `run`, `record`, `doctor`, `gc`, and `version`. There is no `init`, `exec`, `expand`, or `store` subcommand in v1; commands are listed only in the explicit tests file (`tests.yaml` or `tests.json`). `run` and `record` expand a command that selects more than one unit (sections 6.1–6.4). skiptrace does not inject `-count=1` into a command it did not expand. Config is optional YAML or JSON. `skiptrace.yaml` is the file to write by hand; `skiptrace.json` is the same fields. Defaults apply when no config file is present.

### 4.1 Global flags

| Flag | Default | Meaning |
|---|---|---|
| `--config PATH` | search order in section 4.5 | Config file. |
| `--store URL_OR_PATH` | section 3.8 | Store location: a path, `file://...`, or `http(s)://...`. |
| `--overhead-budget DUR` | config `overhead.max_prepare` (`5s`) | Hard cap on preparation time (section 1.5). |
| `--no-overhead-budget` | false | Disable the preparation cap. |
| `--store-import PATH` | none, repeatable | Extra read-only local stores to merge in, such as a restored CI cache. |
| `--readonly` | false | Never write records. |
| `--store-strict` | false | A store write error exits with code 4. |
| `--observer NAME` | `auto` | **v1 implemented:** `auto`, `fanotify-helper`, `strace` only (`fanotify-user`, `preload`, and `LD_PRELOAD` are not v1). |
| `--require-observer` | false | Exit 3 if no observer works. |
| `--format FMT` | `text` | `text` or `json` on stdout. |
| `--report PATH` | none | Also write the JSON report to a file. |
| `--junit PATH` | none | Write JUnit XML, one test case per command. Skipped commands appear as passed with a `skiptrace.skipped=true` property. |
| `--log-level LVL` | `info` | `debug`, `info`, `warn`, `error`. Logs go to stderr. |
| `--color WHEN` | `auto` | `auto`, `always`, `never`. |

### 4.2 Commands

#### `skiptrace run [flags] [NAME_OR_GLOB...]`

Plans and runs the selected commands, or all commands if none are named. Globs use `path.Match` syntax on command names.

| Flag | Default | Meaning |
|---|---|---|
| `--mode MODE` | `select` | `select`: skip unchanged commands. `all`: run everything and record. `verify`: run everything and report every command that would have been skipped but failed (`soundness_violation`). |
| `--jobs N` | config `jobs`, else `runtime.NumCPU()` | Parallel commands. v1 runs commands one at a time (`jobs` defaults to 1). |
| `--fail-fast` | false | Start no new commands after the first failure. |
| `--audit-rate F` | config `audit.rate` (default 0) | Fraction from 0 to 1 of skip-eligible commands to run anyway. A command is audited when the first 8 bytes of `sha256(command_key + salt)`, read as a fraction of 2^64, are below F. A failure in an audited command is a `soundness_violation`. |
| `--audit-salt S` | `$GITHUB_RUN_ID`, else random | Salt for audit selection. |
| `--timeout DUR` | the command's `timeout`, default `30m` | Kill the command after this long. |
| `--kill-grace DUR` | `5s` | After the root process exits, wait this long for leftover processes, then send `SIGKILL` to the process group and to subreaped orphans. |
| `--tag KEY=VALUE` | none, repeatable | Free-form tags, stored in the report only. |
| `--also-always-skip` | false | Run commands that matched `always_skip`. |

#### Not v1 commands

`exec`, `plan`, `explain`, `trace`, `audit`, `init`, `expand`, and `store` are not v1 commands (section 10). Do not implement them. Commands are listed only in the explicit tests file. skiptrace does not inject flags into that argv, except `-count=1` on the per-package commands created by Go expansion when `-count` is absent (section 6.1). Python and Node expansion do not add flags. Gradle expansion replaces eligible bare `test` tasks with qualified tasks.

#### `skiptrace doctor`

Prints a capability report and the observer `auto` would choose. Checks:

- `uname -r`, architecture, distribution.
- fanotify: a probe `fanotify_init`, helper presence, its `security.capability` xattr, group membership, `max_user_marks`, `max_queued_events`, and the repository directory count.
- seccomp: the `Seccomp:` line in `/proc/self/status` (non-zero means a filter is active, typical in containers).
- Yama: `/proc/sys/kernel/yama/ptrace_scope`.
- LSMs: `/sys/kernel/security/lsm`, SELinux mode (`/sys/fs/selinux/enforce`), the `deny_ptrace` boolean (`/sys/fs/selinux/booleans/deny_ptrace`), and the current AppArmor label (`/proc/self/attr/current`).
- strace version and a probe trace.
- Container hints: `/.dockerenv`, `/run/.containerenv`, `/proc/1/cgroup`.
- Toolchains found: `go`, `python3`, `java`, `mvn`, `gradle`.

`--format json` prints a `DoctorReport`. Exit 0 if at least one observer works, 3 if none does.

#### `skiptrace gc`

Deletes old records in the local store. See section 3.12. This is `skiptrace gc`, not `skiptrace store gc`.

#### `skiptrace version`

Prints `skiptrace` and the v1 version string.

### 4.3 Report format

```go
// internal/report/report.go
type Report struct {
	Schema    int             `json:"schema"`   // 1
	Tool      string          `json:"tool"`
	Observer  string          `json:"observer"`
	StartedAt time.Time       `json:"started_at"`
	Commands  []CommandReport `json:"commands"`
	Summary   Summary         `json:"summary"`
}

type CommandReport struct {
	Name       string    `json:"name"`
	Decision   string    `json:"decision"`             // "skip", "run", "audit"
	Reason     string    `json:"reason"`               // see the list below
	MatchedID  string    `json:"matched_record,omitempty"`
	Mismatch   *Mismatch `json:"mismatch,omitempty"`
	Status     string    `json:"status"`               // "pass", "fail", "timeout", "killed", "skipped"
	ExitCode   int       `json:"exit_code"`
	DurationMS int64     `json:"duration_ms"`
	SavedMS    int64     `json:"saved_ms"`             // matched record's duration, for skips
	Recorded   bool      `json:"recorded"`
	Incomplete []string  `json:"incomplete,omitempty"` // why no record was written
	LogPath    string    `json:"log_path,omitempty"`
}

type Mismatch struct {
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Recorded string `json:"recorded"`
	Current  string `json:"current"`
}

type Summary struct {
	Total               int   `json:"total"`
	Ran                 int   `json:"ran"`
	Skipped             int   `json:"skipped"`
	Passed              int   `json:"passed"`
	Failed              int   `json:"failed"`
	Audited             int   `json:"audited"`
	SoundnessViolations int   `json:"soundness_violations"`
	SavedMS             int64 `json:"saved_ms"`
	PrepareMS           int64 `json:"prepare_ms"`
	BudgetMS            int64 `json:"budget_ms"`
	OverheadExceeded    bool  `json:"overhead_exceeded"`
}
```

Reasons: `matched`, `no_record`, `inputs_changed`, `always_run`, `always_skip`, `overhead_budget`, `observer_unavailable`, `flaky`, `store_error`, `audit`, `mode_all`, `signature_invalid`.

Incomplete reasons: `overflow`, `unknown_fid`, `parse_error`, `untraceable_exec`, `io_uring`, `open_by_handle`, `mount_namespace`, `survivor_process`, `flush_timeout`, `read_write_input`, `concurrent_modification`, `network_policy`, `daemon_not_disabled`, `fingerprint_failed`, `device_read`, `timeout`, `killed`.

Text output has one line per event:

```
SKIP  go/pkg/a           matched 3f9c1a2b (saved 41.2s)
RUN   go/pkg/b           inputs_changed repo:pkg/b/b.go
PASS  go/pkg/b           12.3s  recorded
FAIL  py/tests/api       8.1s   exit 1  recorded
RUN   java/core          no_record
PASS  java/core          55.0s  not recorded: network_policy
-- 5 commands: 2 skipped, 3 ran (2 passed, 1 failed). Saved 41.2s. Observer fanotify-helper.
```

With `--jobs 1`, command output streams live with a `[name] ` prefix. Otherwise each command's output is buffered and printed when it finishes. Full logs go to the logs directory from section 3.15.1, or `.skiptrace/logs/<run id>/<name>.log` when the store is in-tree (slashes in names become `__`).

### 4.4 Exit codes

| Code | Meaning |
|---|---|
| 0 | Every selected command passed or was skipped. |
| 1 | At least one command failed, timed out, or was killed, or an audit found a soundness violation. |
| 2 | Usage or config error. |
| 3 | `--require-observer` is set and no observer works, or `doctor` found none. |
| 4 | Store error with `--store-strict`. |
| 5 | Internal error (a bug in skiptrace). |
| 130 | Interrupted by `SIGINT` or `SIGTERM`. Running commands get `SIGTERM`, then `SIGKILL` after `--kill-grace`. |

### 4.5 Config file

The config file is optional YAML or JSON. `skiptrace.yaml` is the file to write by hand. `skiptrace.json` is the same fields, for a generator or a repository that already has it. Unknown fields are an error. YAML is read with `gopkg.in/yaml.v3` into the same value `encoding/json` would decode, then checked with `Decoder.DisallowUnknownFields`.

The extension selects the format. `.yaml` and `.yml` are YAML. `.json` is JSON. Any other extension is JSON when the first non-space byte is `{` or `[`, and YAML otherwise. A UTF-8 BOM is ignored.

With no config file, `run` and `record` read whichever one of `tests.yaml`, `tests.yml`, and `tests.json` exists. More than one of those is an error; set `tests` to choose. None is an error. A YAML config that omits `tests` means `tests.yaml`. A JSON config that omits `tests` means `tests.json`. The tests file's own extension selects its format. The tests file is what an adopting repository adds. The config file is what it adds only to change a default.

Search order. `--config` and `SKIPTRACE_CONFIG` win when set. Otherwise exactly one of the in-repo paths may exist. More than one is an error (exit 2).

1. `--config PATH`
2. `SKIPTRACE_CONFIG`
3. `<repo>/skiptrace.yaml`
4. `<repo>/skiptrace.yml`
5. `<repo>/skiptrace.json`
6. `<repo>/.skiptrace.yaml`
7. `<repo>/.skiptrace.yml`
8. `<repo>/.skiptrace.json`
9. `<repo>/.skiptrace/config.yaml`
10. `<repo>/.skiptrace/config.yml`
11. `<repo>/.skiptrace/config.json`
12. none: built-in defaults. `run` and `record` still read the tests file, as above.

The GitHub Action reads the same names. JSON is passed through. YAML is converted by `action/yaml_to_json.py`, which needs `python3` on the runner. `prepare-run` still writes the generated config as JSON.

YAML that skiptrace accepts is the subset a hand-written config needs. A second document, a duplicate key, an alias (`*`), a merge key (`<<`), or a block scalar (`|` or `>`) is an error. Quote a value that starts with `*`, such as `"**/target/**"`. Quote `true` and `false` when they are text, because those words are booleans. `yes`, `no`, `on`, and `off` are strings. An anchor that is never aliased is allowed. A timestamp stays the original string. `.inf` and `.nan` are rejected. An integer with a leading zero is octal (`010` is 8).

```yaml
version: 1
tests: tests.yaml
observer:
  kind: auto
  helper_path: /usr/libexec/skiptrace/skiptrace-observer
  strace_path: strace
store:
  path: .skiptrace/store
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
always_run: []
always_skip: []
```

`tests.yaml`:

```yaml
commands:
  - name: go/pkg/a
    argv: [go, test, ./pkg/a]
    cwd: .
    lang: [go]
```

Rules:

- `argv` is copied from the tests file and run directly, without a shell and without injected flags. skiptrace does not add `-count=1`.
- `cwd` is repository-relative.
- Unknown fields are an error in either format.
- Glob syntax for `ignore`, `outputs`, `always_run`, and `always_skip`: `**` matches any number of path segments, including in the middle of a pattern. A prefix such as `.git/**` matches `.git` and `.git/config`, not `.github` or `.gitignore`.
- Directory listings omit children that match `ignore` or `outputs`. `.vite/**` and `.vite-temp/**` are outputs even when the config replaces the default `outputs` list, so a Vitest cache directory created during the command does not change the `node_modules` listing.
- `store.path` is the local directory store. There is no HTTP store in v1.

#### 4.5.1 `always_run` and `always_skip`

Both are arrays of globs. They select commands. They do not mean "changes to these files should or should not invalidate tests."

A command matches a glob if its `name` matches, or its `cwd` matches (section 10: name and cwd only). There is no match on recorded input paths and no `always_skip_in_ci`.

`always_run` wins when both would match.

`always_skip`:

- The command is not executed. Decision `skip`, reason `always_skip`. No record is written. It cannot create a fake pass.
- An empty list (the default) skips nothing.

Do not use `always_skip` to ignore documentation or generated files. Use `ignore` (paths that are not inputs) and `shadow.ignore` (new files that should not invalidate every command, Q7). Those keep the tests running. `always_skip` means "do not run these test commands."

Minimal `skiptrace.yaml` that only forces an e2e suite and locally skips tests under `slow/`:

```yaml
version: 1
always_run:
  - "e2e/**"
  - "**/integration/**"
always_skip:
  - slow/**
```

Globs that match no command are ignored. There is no `skiptrace plan` in v1.

See Q26.

---

## 5. CI integration patterns

### 5.1 Principles

- skiptrace itself needs no network access, except an optional internal HTTP store.
- The store persists between runs as files: a CI cache, a CI artifact, a shared directory, or an Artifactory generic repository.
- Pull request runs read the shared store and write nothing shared. Default-branch runs read and write.
- If no observer works, everything runs. The job does not fail for that reason unless `--require-observer` is set.
- The first run (cold start) finds no records. It runs everything, records, and pays the observer overhead once.

### 5.2 Local developer use

Goal: add skiptrace without changing application code, test code, or build files.

```
skiptrace doctor
skiptrace record
skiptrace run
```

Write the tests file by hand (`tests.yaml`, or `tests.json`). Write `skiptrace.yaml` only to change a default. `skiptrace.json` is the same fields. There is no `skiptrace init` and no `skiptrace expand` subcommand. `skiptrace run` does not discover commands that are missing from the tests file. A command that is listed and selects more than one unit is split (sections 6.1–6.4). An argv the strategy does not recognize is run as written.

What an adopting repository does not have to change:

- No imports, agents, listeners, or build-plugin changes in Go, Python, or Java source.
- No edits to `*_test.go`, pytest files, JUnit tests, `go.mod`, `pom.xml`, or Gradle build scripts.
- No preload library. `auto` uses the helper when `skiptrace-observer --probe` succeeds, otherwise strace. If neither works, every command runs and nothing is stored.

skiptrace does not inject `-p no:cacheprovider`, `--no-daemon`, or any other flag into a command it runs as written. Put those in the tests file if the command needs them. Go package expansion adds `-count=1` only on the commands it creates, and only when that argv has no `-count` (section 6.1). A wrapper the team already runs (`make test`, a CI script) can call `skiptrace run` instead of the bare test command. Tests invoked some other way simply run in full.

On a machine without the helper package, strace is the observer. Installing the helper package applies `cap_sys_admin+ep`. If `setcap` is missing, package install fails. It does not succeed without the capability.

### 5.3 GitHub Actions, air-gap friendly

Assumptions: self-hosted runners or GitHub Enterprise Server. The runner image has Go, Python, Java, Maven, and the Gradle distribution, or gets them from internal mirrors. The workflow uses only `actions/checkout`, `actions/cache`, and `actions/upload-artifact`, which GitHub Enterprise Server bundles; air-gapped servers sync them with `actions-sync`. No public service is contacted.

`examples/github-actions/skiptrace.yml`:

```yaml
name: tests
on:
  push:
    branches: [main]
  pull_request:

permissions:
  contents: read

env:
  SKIPTRACE_VERSION: v1.0.0
  SKIPTRACE_DIST: https://artifactory.example.internal/artifactory/tools-generic/skiptrace
  PYTHONDONTWRITEBYTECODE: "1"
  GOPROXY: https://artifactory.example.internal/artifactory/api/go/go-remote
  PIP_INDEX_URL: https://artifactory.example.internal/artifactory/api/pypi/pypi-remote/simple

jobs:
  test:
    runs-on: [self-hosted, linux, x64]
    steps:
      - uses: actions/checkout@v6

      - name: Install skiptrace (pinned, checksum verified)
        run: |
          set -euo pipefail
          if ! command -v skiptrace >/dev/null; then
            curl -fsSL --retry 3 -o /tmp/st.tgz "$SKIPTRACE_DIST/$SKIPTRACE_VERSION/skiptrace_linux_amd64.tar.gz"
            curl -fsSL --retry 3 -o /tmp/st.sha256 "$SKIPTRACE_DIST/$SKIPTRACE_VERSION/skiptrace_linux_amd64.tar.gz.sha256"
            echo "$(cut -d' ' -f1 /tmp/st.sha256)  /tmp/st.tgz" | sha256sum -c -
            mkdir -p "$HOME/.local/bin"
            tar -C "$HOME/.local/bin" -xzf /tmp/st.tgz skiptrace
            echo "$HOME/.local/bin" >> "$GITHUB_PATH"
          fi

      - name: Doctor
        run: skiptrace doctor || true

      - name: Restore skiptrace store
        uses: actions/cache/restore@v6
        with:
          path: .skiptrace/store
          key: skiptrace-v1-${{ runner.os }}-${{ runner.arch }}-${{ github.ref_name }}-${{ github.run_id }}
          restore-keys: |
            skiptrace-v1-${{ runner.os }}-${{ runner.arch }}-${{ github.ref_name }}-
            skiptrace-v1-${{ runner.os }}-${{ runner.arch }}-main-

      - name: Run tests
        env:
          SKIPTRACE_SIGNING_KEY: ${{ github.event_name == 'push' && secrets.SKIPTRACE_SIGNING_KEY || '' }}
        run: |
          set -euo pipefail
          args=(--report skiptrace-report.json --junit skiptrace-junit.xml --audit-salt "${{ github.run_id }}")
          if [ "${{ github.event_name }}" = "push" ]; then
            args+=(--audit-rate 0.02)
          else
            args+=(--readonly)
          fi
          skiptrace run "${args[@]}"

      - name: Save skiptrace store
        if: always() && github.event_name == 'push' && github.ref == 'refs/heads/main'
        uses: actions/cache/save@v6
        with:
          path: .skiptrace/store
          key: skiptrace-v1-${{ runner.os }}-${{ runner.arch }}-${{ github.ref_name }}-${{ github.run_id }}

      - name: Upload report
        if: always()
        uses: actions/upload-artifact@v4
        with:
          name: skiptrace-report
          path: |
            skiptrace-report.json
            skiptrace-junit.xml
            .skiptrace/logs/
```

Why it is built this way:

- Cache keys are immutable, so each run saves under a new key (`run_id`) and restores the newest match by prefix. Records are immutable files, so each restored store is a superset of the earlier ones.
- GitHub cache scoping: a run restores caches from its own branch, the base branch, and the default branch. A cache created by a `pull_request` run is scoped to the merge ref, so the default branch and other pull requests cannot restore it. This workflow saves only from `push` to `main` anyway.
- GitHub evicts caches not accessed for 7 days and enforces a per-repository size limit (10 GB by default). A weekly scheduled job runs `skiptrace store gc` before saving.
- Pull requests run with `--readonly`. They use main's records and cannot poison them.
- `SKIPTRACE_SIGNING_KEY` is set only on `push`. With `store.require_signature: true` in config, a tampered cache entry is ignored.
- The runner arch is in the cache key, because `Platform` is part of the command key anyway.

Helper on self-hosted runners: install the RPM or DEB from Artifactory in the runner image (section 5.5) and add the runner's user to group `skiptrace`. On GitHub-hosted runners, which are not air-gapped, a workflow step can install it with `sudo`:

```yaml
      - name: Install fanotify helper (GitHub-hosted runners only)
        run: |
          sudo groupadd -f skiptrace && sudo usermod -aG skiptrace "$USER"
          sudo install -D -o root -g skiptrace -m 0750 ./skiptrace-observer /usr/libexec/skiptrace/skiptrace-observer
          sudo setcap cap_sys_admin+ep /usr/libexec/skiptrace/skiptrace-observer
```

Group membership added with `usermod` does not apply to the running shell. On hosted runners, use mode `0755` instead, or run later steps through `sg skiptrace -c '...'`.

A second example, `examples/github-actions/skiptrace-artifactory-store.yml`, replaces the cache steps with `--store https://artifactory.example.internal/artifactory/skiptrace-store/<repo>` and two tokens: a read-only token for pull requests and a read-write token available only to `push` on `main`.

### 5.4 Enterprise patterns without the GitHub cache

| Pattern | How | Notes |
|---|---|---|
| Shared directory | `--store /mnt/ci-shared/skiptrace/<repo>` on NFS or CephFS | Rename within one directory is atomic on NFS. Untrusted jobs run `--readonly`; enforce it with filesystem permissions. |
| Artifactory generic repository | `--store https://.../skiptrace-store/<repo>` | Section 3.10. Separate read and write tokens. |
| CI artifact | `skiptrace store export` at the end of trusted jobs, and download the latest artifact at the start | Works with Jenkins, GitLab, and Azure DevOps. Run `gc` before export to bound size. |
| Baked into the runner image | Not recommended. It goes stale fast. | |

Jenkins and GitLab examples are outside v1, but the CLI covers them: `skiptrace store pull`, `skiptrace run`, `skiptrace store push`.

### 5.5 Signing and publishing

The release workflow (`.github/workflows/release.yml`) runs only when an annotated tag `vX.Y.Z` or `vX.Y.Z-*` is pushed. A merge to `main` does not publish a release. GoReleaser (`.goreleaser.yaml`) builds the artifacts:

1. Build `cmd/skiptrace` and `cmd/skiptrace-observer` for `linux/amd64` and `linux/arm64` with `CGO_ENABLED=0`, `-trimpath`, and `-ldflags "-s -w -X main.version=$TAG -X main.commit=$SHA"`. The CLI build also sets `model.ToolVersion`. There is no preload library.
2. Pack both binaries, the license, and the README into one `.tar.gz` per architecture. `SHA256SUMS` covers every artifact. `go version -m` on a released binary is the minimal SBOM: module versions, the commit, and the injected version.
3. Build a deb and an rpm. Each package installs `skiptrace` to `/usr/bin` and the helper to `/usr/libexec/skiptrace/`, creates group `skiptrace`, sets the helper to `root:skiptrace` mode `0750`, and runs `setcap cap_sys_admin+ep` in `postinst`. If `setcap` is missing or fails, the script fails. It must not skip the call or append `|| :`. `packaging/rpm/skiptrace.spec` remains the reference for that scriptlet.
4. Publish the archives, packages, source archive, and `SHA256SUMS` to the GitHub Release for that tag.

Checksum signing and the Artifactory upload are not in this workflow. Both need a release key and a repository URL, and neither belongs in the repository. When those exist, sign `SHA256SUMS` with a detached signature from the key held in KMS or an HSM (`cosign sign-blob --key <kms-uri> --tlog-upload=false`, or GPG). Sigstore keyless signing needs the public Fulcio and Rekor services, so it is out for air-gapped use. Then upload the tarballs, packages, checksums, and signatures. Consumers verify the `SHA256SUMS` signature, then the artifact checksum.

### 5.6 When instrumentation is unavailable

| Situation | Behavior |
|---|---|
| No observer works | Every command runs. No record is written. The report shows `observer_unavailable`. The exit code follows the tests. |
| `--require-observer` | Exit 3 before running anything. |
| The observer fails mid-run | That command's record is incomplete and not written. The command's own result still counts. |
| The store is unreadable | Every affected command runs. A warning is logged. |
| The store is unwritable | Records are not saved. A warning is logged. The exit code follows the tests, or is 4 with `--store-strict`. |

---

## 6. Language-specific extensions

All v1 language support is file-level (L3). Commands come from the explicit tests file. Each language is a `strategy.Strategy`. `expand.BuiltinFactory` is the only list of strategies. The first strategy whose `Applies` is true owns the command. `Applies` looks at argv only. `Expand` may walk the tree or read a build file, and it returns the original command when it is not sure. Section 6.5 describes entity-level work, which is not v1.

To add a language, implement `strategy.Strategy` in a new package and pass `New()` to `BuiltinFactory`. Do not parse that language inside `internal/expand`. Names of expanded commands use `cmdsplit.ChildName`.

### 6.1 Go

v1:

- The tests file names each Go command and its argv. When that argv is `go test` and its package arguments can select more than one package (`./...`, or two or more paths), `run` and `record` run `go list -json` with the same build flags and keep every package that has `TestGoFiles` or `XTestGoFiles`. Each becomes its own command. The name is the parent name plus the package directory relative to the command's `cwd` (`go` and `./orders` become `go/orders`). The argv is the parent's flags, then that one directory. Packages with no tests are omitted. A package that imports them still records their sources, because `go test` opens those files.
- A single package path (`go test ./orders`) is not rewritten. `go list` failure, an unknown flag, a `.go` file list, and `-c`, `-o`, `-coverprofile`, `-cpuprofile`, `-memprofile`, `-blockprofile`, `-mutexprofile`, and `-trace` leave the command whole. Those output flags share one path across packages.
- Expanded commands get `-count=1` when the parent argv has no `-count`. `GOCACHE` stays on. The test cache would otherwise skip re-running a package and hide file reads on the run that records it.
- `go list` runs on every preparation. Its time counts toward the overhead budget. A new package shows up on the next run without an edit to the tests file.
- From a directory that contains `go.work` and no `go.mod`, `go test ./...` does not match the workspace modules. skiptrace lists each module with `go list -m` and then lists that module's packages. One discovered package is still rewritten, because the original `./...` would not run it.
- `always_skip` and `always_run` are matched on the parent name before the split. `always_skip` leaves the parent as one skipped command. `always_run` runs every expanded package whose own name does not match `always_skip`. A pattern that matches an expanded name applies to that package.
- Always-inputs: `go.mod`, `go.sum`, `go.work`, and `go.work.sum` in the module root and in every parent up to the repository root, plus `vendor/modules.txt`.
- Fingerprints `go` and `deps:gomodcache` (section 3.4).
- `//go:embed` files are opened by the `go` command during the build, so R1 records them.
- The `go` command opens the source files of every package it builds to compute action IDs, so dependency packages are observed even when the compile result comes from `GOCACHE`. The fixture tests in section 8.3 confirm this on each supported Go version.
- cgo: the C compiler, headers, and libraries it opens are observed (zones `system` and `toolchain`).
- `GOFLAGS`, `GOOS`, `GOARCH`, `CGO_ENABLED`, `GOEXPERIMENT`, and `GODEBUG` are in the key under the default env mode.

Later:

- Use the test binary's `-test.testlogfile` output (package `internal/testlog`: `getenv`, `stat`, `open`, and `chdir` lines after a `# test log` header) to narrow environment inputs and to see `stat` calls fanotify misses. The flag is internal to the Go command and can change without notice, so it stays opt-in.

### 6.2 Python

v1:

- The tests file names each Python command and its argv. skiptrace does not run pytest collect and does not inject `-p no:cacheprovider`. Put that flag in argv when the command should not use the pytest cache.
- `pytest`, `py.test`, `pytest3`, and `python -m pytest` that select a directory or more than one file become one command per test file. The name is the parent name plus the file path relative to the command's `cwd` (`py` and `tests/test_orders.py` become `py/tests/test_orders.py`). Filename patterns default to `test_*.py` and `*_test.py`. `pytest.ini`, `.pytest.ini`, `pyproject.toml` (`[tool.pytest.ini_options]`), `tox.ini` (`[pytest]`), and `setup.cfg` (`[tool:pytest]`) supply `python_files`, `testpaths`, `norecursedirs`, and `addopts` when those files parse. `--ignore` and `--ignore-glob` are honored.
- `python -m unittest discover` becomes one command per file matching `-p` (default `test*.py`) under `-s` (default `.`) when the effective import root is the command's working directory. The root is `-t` when supplied and the start directory otherwise. With a different start directory and `-t .`, the start directory must be a package. The child argv is `python -m unittest <file>` plus the flags that are not discovery options. Discovery with Python's safe-path or isolated mode, and `python -m unittest` with no arguments, stay whole.
- One file, zero files, a node id containing `::`, an unknown flag that might consume the next argument, and a config or `addopts` value that does not parse leave the command whole. Suite-wide failure limits also keep commands whole (`pytest -x`/`--exitfirst`/`--maxfail`, including config and environment addopts, and unittest `-f`/`--failfast`). Shared outputs and cache selection do too: `--junitxml`, `--cov`, `--lf`, `--ff`, `--nf`, `--sw`, `--doctest-modules`, `--pyargs`, `--override-ini`, and `--collect-only`.
- Always-inputs: `pyproject.toml`, `setup.cfg`, `setup.py`, `tox.ini`, `pytest.ini`, `.python-version`, `requirements*.txt`, `constraints*.txt`, `poetry.lock`, `uv.lock`, `Pipfile.lock`, `pdm.lock`, and every `conftest.py` from the command's directory up to the repository root (absent ones count as `absent`).
- Rule R5 maps `.pyc` reads to sources. The CI example sets `PYTHONDONTWRITEBYTECODE=1`, so `.py` files are always opened.
- The `python` fingerprint includes installed distributions, so installing a new version of a package changes every Python command's inputs under the helper and under strace.
- `.pth` files in `site-packages` are opened at startup and observed under the helper and strace.
- `importlib.import_module`, `__import__`, and entry points end in an `open` of the module file, which R1 records. Failed import probes are negative lookups. R3 covers them inside the repository.
- If `PYTHONHASHSEED` is unset, Python picks a random seed per process. That is non-determinism inside the test, not an input. skiptrace does not set it.

Later:

- Test-level selection with `sys.monitoring` (Python 3.12+, PEP 669) or coverage contexts. That needs an injected Python module, which is a runtime agent.

### 6.3 Java

v1:

- The tests file names each Java command and its argv. skiptrace does not invoke Maven or Gradle to list projects, and it does not inject `--offline` or `--no-daemon`. Put `--no-daemon` in a Gradle argv when the daemon must stay off.
- Maven commands stay whole. A reactor can supply dependencies that are unavailable to an isolated module, and `-am` runs the requested lifecycle in dependency modules too. Users can list individual `-pl <module>` commands when their dependencies are already available.
- Bare `gradle check` (and `gradlew check`) stays whole because verification tasks can exist in projects without test sources. `gradle test` (and `gradlew test`) whose `settings.gradle` or `settings.gradle.kts` lists projects with string `include` calls become one command per project that has test sources: `:core:test`, and `:test` for the root when it has tests. `includeBuild`, `includeFlat`, a non-literal `include`, an unparsed `projectDir`, or both settings files present leaves the command whole. A project with no `src/test` sources whose build file mentions JUnit or a `test` task also leaves the command whole, so a custom test layout is not dropped.
- A single module is not split into test classes. The compiler reads every source, so per-class commands would not skip.
- Gradle must run without a daemon. A daemon started by an earlier command does the work outside the observed process tree, and the helper drops its reads as unrelated. skiptrace refuses to record a Gradle command unless its argv has `--no-daemon` or `gradle.properties` sets `org.gradle.daemon=false` (incomplete reason `daemon_not_disabled`). See Q17.
- Maven Surefire forks test JVMs as child processes, which stay in the tree.
- Always-inputs: every `pom.xml`, `.mvn/**`, `mvnw`, `build.gradle`, `build.gradle.kts`, `settings.gradle`, `settings.gradle.kts`, `gradle.properties`, `gradle/wrapper/gradle-wrapper.properties`, `gradle/libs.versions.toml`, and `**/gradle.lockfile`.
- The JVM opens jars in `~/.m2/repository` and `~/.gradle/caches/modules-2`, so R1 hashes them (zone `deps`) under the helper and strace. Release versions rarely change. SNAPSHOT jars do, and the hash catches that.
- `Class.forName`, `ServiceLoader`, and reflection load classes from jars or class directories that are opened, so file-level coverage holds at jar granularity. JNI `System.loadLibrary` ends in `dlopen`, which opens the `.so`, so R1 records it.
- `target/` and `build/` are `outputs`.
- Maven `test` and `surefire:test`, when the program is `mvn` or `mvnw`, select tests inside that command. skiptrace builds an agent jar under `.skiptrace/agent` and passes it only on the child process's `JAVA_TOOL_OPTIONS`. The agent rewrites JUnit runner classes only and opens a sentinel at each test boundary. Dependencies of a test are the source files and resources opened in its window. A private or static method change selects a test when a class that test opened names the method in its constant pool. Anything else selects every test that lists the changed file. An ambiguous window, class file, or source fails closed and the whole command runs. Per-test sources are left out of the command's file inputs, so editing one does not by itself rerun every test. Directory listings, `pom.xml`, and the other always-inputs stay. A new file changes a directory listing and runs every test. A filtered run keeps command inputs the previous record saw and this run did not open, including a jar only a skipped test loaded. A filtered run that cannot be sliced does not replace the stored record. The Java strategy owns this selection. The runner asks the factory for a trace selector and does not recognize Maven itself. Gradle commands are not selected this way.

### 6.4 Node and TypeScript

File-level. The tests file names each command. `node --test` that selects more than one file becomes one command per file. JavaScript patterns are `*.test.js`, `*-test.js`, `*_test.js`, `test-*.js`, `test.js`, and files under `test/`, including `.cjs` and `.mjs`. The same shapes for `.ts`, `.cts`, and `.mts` are included unless the argv has `--no-strip-types` (Node 24) or `--no-experimental-strip-types`. `node_modules` and dot directories are not walked. A directory positional is not expanded: Node runs that argument as a file. A glob positional is expanded. `--watch`, coverage, `--test-shard`, and `--test-reporter-destination` leave the command whole.

`npm test`, `pnpm test`, and `yarn test` whose `scripts.test` is a `node --test` command are split the same way, and the child argv is `node --test <file>` so the script's own paths are not appended. A command that runs every workspace (`npm test --workspaces`, `pnpm -r test`, `yarn workspaces foreach test`) becomes one command per workspace that has a test script. Workspaces come from `package.json` `workspaces` or from `pnpm-workspace.yaml` `packages`. A glob or YAML shape this parser does not understand leaves the command whole. Yarn options outside the supported global flags keep the command whole, including options written with `=`. One file, or one workspace, stays as written.

- Node 24 runs `.ts` files by stripping types, so `node --test` on a TypeScript file opens the `.ts` source. An edit to a file the command opened reruns it.
- Type stripping erases `import type` and does not open that module. A command that must notice a type-only change includes `tsc --noEmit` in the same argv. A command that runs emitted JavaScript includes `tsc` in that same argv, and the emit directory belongs in `outputs`.
- Always-inputs, when the file exists at the repository root: `package.json`, `package-lock.json`, `pnpm-lock.yaml`, and `yarn.lock`. A change reruns every command, including one that never opens the lockfile. Yarn Classic and Yarn Berry both use `yarn.lock`.
- `npm test`, `pnpm test`, and `yarn test` run the package `test` script in a child process. strace follows that child, so the files the test opens are inputs. Node 24's epoll `io_uring` does not hide those opens (section 7.11). A watch process or a package-manager daemon that keeps running after the traced command exits is outside the trace.
- Files opened under `node_modules` are inputs. That tree is not an output and not ignored.
- The checked-in fixtures are `testdata/fixtures/node` (Node's test runner, npm, pnpm, and Yarn Classic), `testdata/fixtures/typescript` (the same, on `.ts` files), and `testdata/fixtures/yarn-berry` (`corepack yarn@4.12.0 test`).

### 6.6 Jest and Vitest

Jest and Vitest stay one process. A file-per-process split pays runner startup once per file, and a shared edit can cost more than the full suite. skiptrace instead records the files each test file loaded, hashes their contents, and the next run is one invocation of the affected files.

The unit of skipping is still a command name in the result list. Each test file is its own name (`web` and `src/a.test.ts` become `web/src/a.test.ts`) and its own record. The record key uses the original argv, not the filtered argv, so a different subset still matches the stored record. One process exit is shared. The summary counts that process duration once.

A file runs when it has no complete passing record, when a recorded input changed, when it failed inside the flaky window, or when `record` mode is on. A file with no report entry is not stored and runs next time. Files the observer opened and no test file's report claimed are inputs of every test file that ran. Recording them on every file can rerun more than the ideal set. Omitting them would be a wrong skip.

`package.json`, `package-lock.json`, `pnpm-lock.yaml`, and `yarn.lock` at the repository root stay inputs of every test file, the same JavaScript always-inputs as section 6.4. The runner config that the command actually loaded is an input because the process opens it.

These commands stay whole. The original argv runs, and skiptrace stores one record for that command:

- Watch mode, coverage, sharding, a browser project, and a typecheck project.
- A package script joined by a shell operator (`&&`, `|`, `;`, `` ` ``, `$`).
- Workspace fanout (`npm test --workspaces`, `pnpm -r test`, `yarn workspaces foreach test`).
- A config or flag the selector does not understand, or a list of test files that fails.
- Fewer than two test files.

Vitest owns `vitest run` and `vitest --run`, and an `npm` / `pnpm` / `yarn` test script whose `scripts.test` is that command. The report comes from one Vitest process. Vitest 3 is the floor: selection does not require `experimental.recordDependencies` (Vitest 5.1). The module graph of that process attributes an imported module to each test file that imported it, including dynamic imports that ran. Files read with `fs` are not in that graph. The observer supplies them, and they are attached to every test file that ran. Type-only imports are erased before Vitest loads them, so `tsc` stays its own command.

Jest owns `jest` and a package test script whose script is `jest`. Jest's `--onlyChanged` graph is not the skip decision: it has no dynamic `require`. A setup file in the worker records the modules and files that test file loads. Several workers write separate report files and skiptrace unions them. Native ESM (`extensionsToTreatAsEsm`) stays one command. A hook that does not load leaves the command whole.

The package.json that is read is the one in the command's working directory. The process working directory is not used, so a tests file entry with `cwd` `apps/web` selects that package's script. The read does not start a process. A missing package.json leaves the command with the Node strategy, which still owns `node --test`. The runner binary is `node_modules/.bin/<runner>` in that package or in a parent directory up to the repository root. pnpm hoists it to the workspace root. A missing binary leaves the command whole.

### 6.5 Entity-level tracking (later, not v1)

Entity-level tracking narrows a file input to the parts of the file that the command used. A change to an unused function in a read file would then not rerun the command.

Model extension:

```go
type EntityInput struct {
	File   string `json:"f"` // normalized path, same form as Input.Path
	Entity string `json:"e"` // "go:func:pkg.Name", "py:func:mod.Class.meth", "java:method:com.x.C#m(I)V"
	Value  string `json:"v"` // sha256 of the entity's normalized source span or bytecode
}
```

Rules that keep it safe:

- A file input may be replaced by entity inputs only if the language extension proves that the file's non-entity parts are unchanged. Non-entity parts are package clauses, imports, package-level variables, constants, types, and `init` functions in Go; module-level statements, decorators, and class bodies in Python; fields, static initializers, annotations, and the class hierarchy in Java. Any change there falls back to the whole-file hash.
- Usage comes from coverage data: Go `-coverprofile` with `-coverpkg`, Python `sys.monitoring`, JaCoCo for Java. Code that ran is used. Code that did not run counts as unused only where the coverage tool instruments it.
- Non-code files stay file-level.
- `ObserverSem` and `schema` both bump when entity inputs ship.

---

## 7. Edge cases

### 7.1 Flaky tests

- A command is flaky if, among its last `flaky.window` records (default 20) with identical inputs, both `pass` and `fail` exist.
- With `flaky.retry_on_fail: true` (default `false`), `skiptrace run` reruns a failed command once. A pass on retry sets `Result.Flaky`, and the command still counts as failed (exit 1).
- `flaky.policy: "always-run"` (default): a command with a flaky record in the window never skips. `"skip-on-pass"` allows skips from clean pass records.
- `skiptrace store ls --flaky` lists flaky commands.

### 7.2 Generated files

- Generated by the same command (Maven `target/`, `go generate` inside the command): outputs (R9), excluded.
- Generated by an earlier CI step and not committed: inputs. If the generator is not deterministic (timestamps, random ordering), the hash changes every run and the command never skips. Fix the generator, move generation into the command, or list the file in `outputs` and add a deterministic input with `inputs`.
- Committed generated files: ordinary repository inputs.

### 7.3 `go.mod`, `go.sum`, build files, and lockfiles

They are always-inputs (R7). A `go.sum` change reruns every Go command in that module, and a `pom.xml` change reruns every Maven command. This is coarse and correct. A later refinement can map `go.sum` lines to the module directories each command opened under `GOMODCACHE`.

`package.json`, `package-lock.json`, `pnpm-lock.yaml`, and `yarn.lock` at the repository root are always-inputs of every command when the file exists. A change reruns the list, including a command that never opens the lockfile.

### 7.4 Dynamic loading

| Mechanism | Covered by |
|---|---|
| `dlopen` (C, Python extensions, JNI) | `open` of the `.so` (R1), seen by the helper and by strace. |
| Go `plugin.Open` | `dlopen`, same as above. |
| Go reflection | No file access. The code is in the binary, whose sources are inputs. |
| Python `importlib`, `__import__`, entry points | `open` of the module file (R1). Probes in the repository are covered by R3. |
| Java `Class.forName`, `ServiceLoader` | Jar or class file open (R1). |
| `LD_LIBRARY_PATH`, `PYTHONPATH`, `CLASSPATH` | Environment, part of the key. |

### 7.5 Timestamps and non-determinism

- skiptrace never uses `mtime` as an input value. Fresh checkouts set new `mtime` values, so content hashing is what makes CI hits possible.
- `mtime` appears only in the local stat cache (behind the racy guard). `ctime` appears only in R9 and R10, compared with the command start time.
- The start time comes from `CLOCK_REALTIME`. On filesystems with coarse timestamps (detected through `statfs` type: FAT, some network filesystems), skiptrace subtracts 2 seconds from the start time before comparing, so a write in the first moments of a run is not missed.
- Tests that depend on time, randomness, or ordering are flaky by nature. Section 7.1 applies.

### 7.6 Writes versus reads

Rule R9 handles them. A file that the command both reads and writes, and that is not in `outputs`, makes the record incomplete, so the command runs next time. Common causes: tools that update a cache file inside the repository, the pytest cache (turned off by `-p no:cacheprovider`), and `.coverage` (in the default `outputs`).

### 7.7 Network and databases as inputs

- Network use observed by strace makes a record non-reusable unless allowed (R11). fanotify does not see sockets.
- `network.allow` entries look like `{"host": "127.0.0.1", "port": 5432, "reason": "postgres service container"}`. The identity of an allowed service should also be an input: put its image digest in the command's `env.set` (for example `PG_IMAGE_DIGEST`), so a new image reruns the command.
- Package downloads (Go proxy, Maven mirror, PyPI mirror) land in files that are then read and hashed, so a download whose result is a file is covered. With `--offline` expansion, commands do not download.
- Docker: a test that talks to the Docker daemon (`/var/run/docker.sock`, Testcontainers) does work outside the tree. strace sees the `connect`. Under fanotify, leave such commands at the default `"network": "unknown"`, so they always run.

### 7.8 Processes outside the tree

- Daemons (Gradle daemon, Bazel server, compiler cache servers, Docker) read files outside the tree. Their reads are not attributed. Turn them off (`--no-daemon`) or mark the command `always_run`.
- Leftover processes after the root exits are killed after `--kill-grace`. If any survive `SIGKILL` (for example, stuck in uninterruptible sleep), the record is incomplete (`survivor_process`).
- Mount namespaces: a command that unshares its mount namespace can mount things the helper does not watch. The runner records `/proc/<pid>/ns/mnt` for each PID it sees in events (helper and strace) and compares it with its own. Any difference makes the record incomplete (`mount_namespace`). Under strace, `unshare`, `setns`, `mount`, and `clone` with `CLONE_NEWNS` are seen directly.

### 7.9 Security constraints in enterprise

| Constraint | Effect | Handling |
|---|---|---|
| No root | The main binary never needs root. | The helper uses one file capability. The unprivileged modes need none. |
| `CAP_SYS_ADMIN` is broad | Granting it to a helper is a real decision. | The helper drops every other capability, clears `CAP_SYS_ADMIN` after setup, sets `no_new_privs`, filters events by caller UID, restricts marks to allowed roots, never reads file contents, and exits with its parent. Its source stays small (target under 800 lines) and gets a separate security review. |
| Seccomp in containers | The default Docker profile blocks `fanotify_init` without `CAP_SYS_ADMIN`, blocks `bpf` without `CAP_BPF` or `CAP_SYS_ADMIN`, blocks `io_uring_*`, and allows `ptrace` on 4.8+. | In containers, `auto` falls through to strace. Running the helper on the host is possible only if the CI design allows it. |
| Yama `ptrace_scope` | 0 or 1: strace works. 2: needs `CAP_SYS_PTRACE`. 3: no tracing at all. | `doctor` reports it. strace is unavailable at 2 and 3. |
| Unprivileged eBPF | `unprivileged_bpf_disabled` 1 or 2 blocks `bpf()` without `CAP_BPF` or `CAP_SYS_ADMIN`. | Not used in v1. |
| `CAP_DAC_READ_SEARCH` | Needed for `open_by_handle_at`, which resolves fanotify FID handles to files. | Not needed. The helper uses descriptor mode and `readlink` on the event fd. |
| SELinux | The `deny_ptrace` boolean blocks strace. Policy may deny `fanotify_init` or the capability. | `doctor` reads the boolean and the enforcing mode. A policy module for the helper (`packaging/selinux/`) is later work. |
| AppArmor | A profile may deny `ptrace` or `capability sys_admin`. | `doctor` reports the current label. An AppArmor profile for the helper is later work. |
| Air-gapped | No outbound network. | skiptrace makes no network calls of its own. No telemetry, no update checks. Docs live in the repository. |
| Secrets | Env values could leak through records. | Values are never stored, only hashes. Redacted names use HMAC (section 3.5). Paths are stored and can reveal file names. Logs stay on the runner unless uploaded. |

### 7.10 Audit logging of the tracer

- The helper writes start and stop lines to syslog (`LOG_AUTHPRIV`) and to stderr, with caller UID, PID, marked mounts, event count, dropped-event count, and overflow count. Example: `skiptrace-observer: action=start uid=1001 pid=4242 mounts=/,/home kernel=5.14.0-427.el9 version=v1.0.0`.
- Administrators can add an auditd rule on helper execution: `-w /usr/libexec/skiptrace/skiptrace-observer -p x -k skiptrace`.
- The main binary writes `run.json` in the logs directory from section 3.15.1 (or `.skiptrace/logs/<run id>/` when the store is in-tree) with the observer, the decisions, prepare time, budget, and the record IDs written.
- `FAN_ENABLE_AUDIT` applies only to permission events, which skiptrace does not use.

### 7.11 Other cases

- 32-bit processes on x86-64: fanotify and strace see them.
- `io_uring`: file opens submitted through `io_uring` are not `openat`, so strace cannot see them. fanotify does see them. Libuv's file ring is the one created with `IORING_SETUP_SQPOLL`. Node 24 also calls `io_uring_setup` without that flag to batch epoll; those file opens still show up as `openat`, and that ring does not make the record incomplete. A setup with `IORING_SETUP_SQPOLL`, or a setup whose flags cannot be read, does.
- Large files are hashed by streaming. A warning is logged above `hash.max_file_size_warn` (default 256 MiB).
- Paths that are not valid UTF-8 are stored with each invalid byte written as `%XX` and each literal `%` as `%25`. The encoding is reversible and stable.
- Tests that rewrite the working tree (golden-file updates with `-update`): R9 or R10 makes the run non-reusable.

---

## 8. Testing strategy for the tool

### 8.1 Unit tests (`go test ./...`)

- `internal/hash`: content, listing, and absent hashing against fixed vectors. Stat cache racy guard with a fake clock.
- `internal/model`: canonical JSON stability (golden files), record ID computation, signature round trip.
- `internal/record`: table tests for R1 to R12 with synthetic event streams. No kernel needed.
- `internal/plan`: lookup over an in-memory store: candidate order, first mismatch, flaky and signature filters.
- `internal/observe/strace`: parser golden tests on captured strace output, including hex strings, `<unfinished ...>` and `resumed>` lines, signals, and exits.
- `internal/config`: validation errors with exact messages.

### 8.2 Kernel integration tests (`go test -tags integration ./internal/observe/...`)

These run on real kernels: GitHub-hosted Ubuntu 22.04 and 24.04 with the helper installed through `sudo setcap`, and self-hosted RHEL 8 (4.18) and RHEL 9 (5.14) runners. Each backend must report the expected events for small C and Go programs that open, `stat`, list, exec, `dlopen`, fork, and daemonize. A test skips with a clear message when its backend is unavailable. The job then asserts which backends ran, so a silent skip cannot pass. The suite also covers fanotify mount marks on overlayfs (container root filesystems), which this spec has not verified (appendix C).

### 8.3 Fixture projects (`testdata/fixtures/`)

Each fixture is a small real project with a `scenarios.json` file. The e2e harness copies the fixture to a temp directory, runs `git init`, runs `skiptrace run`, applies each scenario's edits in order, runs again, and compares the commands that ran with the expected set.

| Fixture | Contents |
|---|---|
| `go-basic` | Module with packages `a`, `b`, `c`. `a` imports `b`. `b`'s test reads `testdata/input.txt`. `c` uses `//go:embed` and `os.ReadDir("testdata")`. One package has an `integration` build tag. |
| `python-basic` | `src/app/` package, `tests/unit/`, `tests/integration/`, a root `conftest.py`, a data file loaded with `importlib.resources`, and a plugin loaded by `importlib.import_module` from a string. |
| `java-maven` | Modules `core` and `api` (`api` depends on `core`), JUnit 5, a test resource file, a `ServiceLoader` provider. |
| `java-gradle` | Same layout with the Gradle wrapper checked in. The wrapper distribution and dependencies are pre-seeded in the CI image for air-gapped runs. |

Scenario format, shown for `go-basic`:

```json
[
  {"name": "cold start",       "edit": [], "expect_run": ["*"]},
  {"name": "no change",        "edit": [], "expect_run": [], "exact": true},
  {"name": "edit leaf",        "edit": [{"path": "b/b.go", "append": "\n// x\n"}], "expect_run": ["go/a", "go/b"]},
  {"name": "edit testdata",    "edit": [{"path": "b/testdata/input.txt", "content": "y"}], "expect_run": ["go/b"]},
  {"name": "add listed file",  "edit": [{"path": "c/testdata/new.txt", "content": "z"}], "expect_run": ["go/c"]},
  {"name": "root file added",  "edit": [{"path": "NOTES.md", "content": "x"}], "expect_run": ["*"]},
  {"name": "go.sum touched",   "edit": [{"path": "go.sum", "append": "\n"}], "expect_run": ["*"]}
]
```

For `python-basic`, one scenario adds `tests/unit/conftest.py` and expects `py/tests/unit` to run (rule R3), and one edits a `.py` file while a stale `.pyc` exists and expects a run (rule R5).

`expect_run` lists commands that must run. The harness fails if any of them skipped, because that is a soundness bug. It reports extra runs without failing, unless the scenario sets `"exact": true`.

### 8.4 Soundness tests

- Mutation e2e: for each fixture, the harness applies generated edits that break a test (flip an asserted constant in a file the test reads, delete a resource, add a shadowing module). After each edit, `skiptrace run` must exit 1. Exit 0 means a wrong skip.
- `skiptrace run --mode verify` runs nightly on the fixtures and on two or three real internal repositories.
- Fidelity audit: `skiptrace audit fidelity` runs on every fixture command. The CI job fails if strace finds a `file` or `absent` input that fanotify's record does not cover. This measures fanotify's blind spots on real code and guards rules R3 to R7.
- Property tests with Go fuzzing (`testing.F`): random file trees and event streams through the recorder. The property: any change to an observed file, an always-input, or a file in a shadow directory causes a mismatch.

### 8.5 Fuzzing

`go test -fuzz` targets: the strace line parser, the helper protocol decoder, the config decoder, the record decoder, and the path normalizer.

### 8.6 Performance benchmarks

Scripts in `bench/` run each fixture and two larger open-source projects (vendored snapshots, for air-gapped runs) under each observer and under none. They report wall time, CPU time, and events per second. v1 targets: fanotify-helper overhead at most 10 percent of wall time, strace at most 60 percent, and planning 1,000 commands with a warm stat cache in under 2 seconds. A run whose preparation would exceed `min(5s, 0.30 * T_full)` must fall back to running every command, and the test asserts that no command was skipped in that run. A fixture that `git switch`es between two branches, each with a distinct passing input set, must skip on the return switch after GC would have run. These are goals to measure, not measured facts.

### 8.7 Security tests

- The helper refuses mounts outside allowed roots, drops other users' events, exits when stdin closes, and has an empty `CapEff` in `/proc/self/status` after setup.
- A tampered or unsigned record is ignored when `require_signature` is on, and the command runs.

---

## 9. Repository name and project structure

Repository: `github.com/besmiralia/skiptrace` (decision L5). Go module path: `github.com/besmiralia/skiptrace`. The `go` directive in `go.mod` names the oldest Go release the Go team still supports when implementation starts.

Module dependencies: the standard library, `golang.org/x/sys/unix` for fanotify, and `gopkg.in/yaml.v3` for YAML config. JSON config uses `encoding/json`. Go 1.27, toolchain go1.27.4.

```
skiptrace/
  go.mod                        go 1.27, toolchain go1.27.4
  cmd/skiptrace/                run, record, doctor, gc, version
  cmd/skiptrace-observer/       fanotify helper; inode marks; cap_sys_admin+ep
  internal/                     config, engine, expand, strategy, golang, python, java, node, observe, plan, record, store, doctor, hash
  packaging/deb/postinst        setcap; fails if setcap is missing
  packaging/rpm/skiptrace.spec  %post setcap; fails closed
  testdata/fixtures/            go, python, java, node, typescript, yarn-berry; fixtures still use tests.json
  e2e/
  examples/github-actions/
  docs/spec.md
  docs/go.md docs/python.md docs/java.md docs/typescript.md docs/developer.md
  .github/workflows/ci.yml      actions/checkout@v6, actions/setup-go@v6, Go 1.27.x, actions/setup-node@v7, Node 24
```

There is no `preload/`, no `fanotify-user` package, no HTTP store, and no `init` / `exec` / `plan` / `explain` command. The `fake` observer is compiled only with `-tags skiptrace_fake`.

---

## 10. Closed for this v1 (not open)

Decisions L1–L7 and the items below are closed for v1. Draft text elsewhere in this file is not v1 behavior when it disagrees with this section.

**Observers:** `fanotify-helper` and `strace` only (`auto` tries the helper when its fanotify probe succeeds, else strace, else fail closed). No `fanotify-user`, `preload`, or `LD_PRELOAD` in v1.

**CLI:** `run`, `record`, `doctor`, `gc`, `version`. No `skiptrace init`.

**Argv:** commands come from the explicit tests file. skiptrace does not inject flags into a command it runs as written. Go package expansion (section 6.1) adds `-count=1` to the per-package commands it creates when `-count` is absent. Gradle expansion uses qualified task paths. Python and Node expansion add no flags. Jest and Vitest selection (section 6.6) may pass the test-file arguments and the reporter or setup file that records which files each test loaded. The stored command key stays the original argv.

**`always_run` / `always_skip`:** name and cwd selectors only. `always_run` wins. `always_skip` writes no record. No `always_skip_in_ci` and no always-run-by-recorded-input-path.

**Helper marks:** the helper marks the target tree (inode marks), not `FAN_MARK_MOUNT` of the whole mount. Capability is `cap_sys_admin+ep` only.

---

## Appendix A. Closed v1, not an implementation backlog

Section 10 is the v1 scope. This appendix is not a list of work to do.

v1 is the engine, the local JSON store, `run` / `record` / `doctor` / `gc` / `version`, the strace observer, and the fanotify helper with inode marks and `cap_sys_admin+ep`. Commands come from the tests file. Config is optional YAML or JSON; `skiptrace.yaml` is the file to write by hand. CI uses `actions/checkout` and `actions/setup-go` at v6 and Go 1.27.x.

Not in v1, and not open: `fanotify-user`, `LD_PRELOAD`, injecting flags into a command that is run as written, and the commands `init`, `exec`, `plan`, `explain`, `trace`, `audit`, `expand`, and `store`. Go package expansion adds `-count=1` only to commands it creates (section 6.1). Language strategies may add the selector that names the unit they split out (for example, a Gradle task path or one test-file argument). A `fake` observer exists only when tests are built with `-tags skiptrace_fake`. Production help does not list it, and production `Select("fake")` does not observe.

## Appendix B. Sources checked

- `fanotify_init(2)`, `fanotify_mark(2)`, `fanotify(7)` (man-pages 6.19 on man7.org, fetched 2026-11-28): unprivileged use since 5.13 and 5.10.220 with its limits (FID required, inode marks only, no PID for other processes); `FAN_MARK_FILESYSTEM` since 4.20 and `FAN_MARK_MOUNT` both need `CAP_SYS_ADMIN`; `FAN_REPORT_FID` 5.1; `FAN_REPORT_DIR_FID` and `FAN_REPORT_NAME` 5.9; `FAN_REPORT_PIDFD` 5.15 and 5.10.220; `FAN_REPORT_TID` 4.20; `FAN_OPEN_EXEC` 5.0; `FAN_UNLIMITED_QUEUE` needs `CAP_SYS_ADMIN`; readdir did not generate `FAN_ACCESS` before 3.16; 16384-event queue limit and 8192-mark limit before 5.13; mount marks see only accesses through that mount; `FAN_MARK_MOUNT` cannot carry directory-entry events; `FAN_EVENT_ON_CHILD` covers immediate children only; no permission check when the kernel hands the listener a descriptor.
- `seccomp(2)`, `seccomp_unotify(2)`: `SECCOMP_RET_USER_NOTIF` and `SECCOMP_FILTER_FLAG_NEW_LISTENER` 5.0; `SECCOMP_USER_NOTIF_FLAG_CONTINUE` 5.5; `SECCOMP_FILTER_FLAG_WAIT_KILLABLE_RECV` 5.19; one listener filter per thread (`EBUSY`); `no_new_privs` requirement; `SECCOMP_RET_TRACE` re-check changed in 4.8.
- `ptrace(2)`: Yama `ptrace_scope` values 0 to 3 and their meaning; `PTRACE_O_TRACESECCOMP` 3.5; `PTRACE_O_EXITKILL` 3.8; `PTRACE_GET_SYSCALL_INFO` 5.3.
- `capabilities(7)`: `CAP_BPF` and `CAP_PERFMON` added in 5.8.
- Kernel docs, `admin-guide/sysctl/kernel`: `unprivileged_bpf_disabled` values 1 and 2.
- `strace(1)`: `--seccomp-bpf` needs `-f` and falls back when filter setup fails; `%file`, `%process`, `%network`; `-xx`; `--decode-fds`; `-qq`.
- `openat2(2)` 5.6; `statx(2)` 4.11; `pidfd_getfd(2)` 5.6.
- Docker seccomp docs and the moby default profile (`profiles/seccomp/default.json`): `ptrace` and `process_vm_readv` allowed on 4.8+; `fanotify_init` only with `CAP_SYS_ADMIN`; `bpf` only with `CAP_BPF` or `CAP_SYS_ADMIN`; `io_uring_*` blocked; `seccomp` allowed; `open_by_handle_at` only with `CAP_DAC_READ_SEARCH`.
- GitHub Docs, dependency caching reference: branch and merge-ref scoping, 7-day eviction, 10 GB default limit.
- Go source: `src/internal/testlog/log.go`, `src/testing/internal/testdeps/deps.go`, `src/cmd/go/internal/test/test.go` (`-test.testlogfile`, `# test log` header).

## Appendix C. Unverified facts and assumptions

- The strace version that added `--seccomp-bpf` (5.3) is from memory. The man page gives no version. `doctor` probes the flag instead.
- BPF LSM since 5.7, and tracing programs needing `CAP_BPF` plus `CAP_PERFMON`, are from memory. They affect only the eBPF option, which is not chosen.
- That the SELinux `deny_ptrace` boolean blocks strace, and that SELinux or AppArmor policy may block `fanotify_init`, are assumptions. `doctor` checks the live system.
- fanotify mount marks on overlayfs (container root filesystems) are not verified. The integration suite tests them before the helper is supported inside containers.
- Kubernetes `RuntimeDefault` seccomp profiles are assumed to match Docker's for `fanotify_init` and `ptrace`.
- The default `max_user_marks` on 5.13+ kernels is not in the man page. `doctor` reads the live value.
- Enterprise kernels backport features to older version numbers (the man pages already list 5.10.220 backports). skiptrace probes features at runtime rather than parsing `uname -r`.
- That the `go` command opens every source file of every built package, even on a build-cache hit, is from knowledge of how it computes action IDs. Fixture tests confirm it per Go version (section 6.1).
- GitHub-hosted runners granting passwordless `sudo` is general knowledge, not checked in this session.
- Overhead targets in section 8.6 are goals, not measurements.
