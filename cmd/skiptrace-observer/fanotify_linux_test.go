//go:build linux

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestParseFanotifyBufNoUnlockPanic(t *testing.T) {
	events := map[string]fanEvent{}
	// empty buffer must not panic
	parseFanotifyBuf(nil, events, 1, "/tmp/repo")
}

func TestParseFanotifyBufOverflow(t *testing.T) {
	events := map[string]fanEvent{}
	meta := unix.FanotifyEventMetadata{
		Event_len: uint32(unsafe.Sizeof(unix.FanotifyEventMetadata{})),
		Mask:      unix.FAN_Q_OVERFLOW,
		Fd:        -1,
	}
	buf := unsafeBytes(meta)
	ov, why := parseFanotifyBuf(buf, events, 1, "/tmp/repo")
	if why != "" || !ov {
		t.Fatalf("overflow=%v reason=%q", ov, why)
	}
}

func TestClassifyDirEventAndUnmarkedBackstop(t *testing.T) {
	if got := classifyDirEvent(unix.IN_CREATE, 1, "brandnew.txt", nil, nil); got != "" {
		t.Fatalf("new file in a marked directory: %q", got)
	}
	if got := classifyDirEvent(unix.IN_CREATE|unix.IN_ISDIR, 1, "newdir", nil, nil); got != "new_directory" {
		t.Fatalf("mkdir: %q", got)
	}
	if got := classifyDirEvent(unix.IN_Q_OVERFLOW, 1, "", nil, nil); got != "inotify_overflow" {
		t.Fatalf("overflow: %q", got)
	}
	root := t.TempDir()
	id, err := dirIDOf(root)
	if err != nil {
		t.Fatal(err)
	}
	marked := map[dirID]struct{}{id: {}}
	if got := unmarkedDirectory(root, marked); got != "" {
		t.Fatalf("marked root: %q", got)
	}
	if err := os.MkdirAll(filepath.Join(root, "newdir", "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	if got := unmarkedDirectory(root, marked); got != "new_directory" {
		t.Fatalf("nested new directory: %q", got)
	}
}

func TestFanotifyNewFileAfterWalkNotSilentlyComplete(t *testing.T) {
	m := fanotifyMarkMask(true)
	if m&unix.FAN_EVENT_ON_CHILD == 0 {
		t.Fatal("directory inode marks without FAN_EVENT_ON_CHILD miss files created after the walk while Complete stays true")
	}
	if fanotifyMarkFlags()&unix.FAN_MARK_MOUNT != 0 {
		t.Fatal("v1 marks inodes, not the mount")
	}
	if fanotifyMarkMask(false)&unix.FAN_EVENT_ON_CHILD != 0 {
		t.Fatal("FAN_EVENT_ON_CHILD belongs on directory marks")
	}
}

// TestFanotifyNewNestedDirectoryNotSilentlyComplete runs the helper.
// During the child it creates a directory, opens a file inside it, and opens
// a file in a further nested directory, while also opening a file that
// existed at mark time so the trace is not empty.
// FAN_EVENT_ON_CHILD covers only immediate children of directories that were
// marked. A mask-bit check does not catch this.
func TestFanotifyNewNestedDirectoryNotSilentlyComplete(t *testing.T) {
	repo := t.TempDir()
	existing := filepath.Join(repo, "existing.txt")
	if err := os.WriteFile(existing, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	// Hold the opens in the shell and stay alive so /proc/<pid>/stat is still
	// readable when the event is parsed. A short-lived cat makes the pid
	// vanish, the helper fail closed with unattributed_pid, and this test
	// would pass without ever showing the missing nested open.
	script := `
set -eu
repo=$1
exec 3<"$repo/existing.txt"
mkdir "$repo/newdir"
echo data > "$repo/newdir/file.txt"
mkdir "$repo/newdir/nested"
echo data > "$repo/newdir/nested/deep.txt"
exec 4<"$repo/newdir/file.txt"
exec 5<"$repo/newdir/nested/deep.txt"
sleep 0.5
`
	fr := linuxFanotifyObserve([]string{"/bin/sh", "-c", script, "sh", repo}, repo)
	if fr.Reason == "fanotify_init" || fr.Reason == "fanotify_mark" {
		t.Skipf("fanotify did not run (%s); this test needs CAP_SYS_ADMIN", fr.Reason)
	}
	if !fanotifyHasRel(fr.Events, repo, "existing.txt") {
		t.Fatalf("pre-existing open missing; trace would be empty and cannot show the hole: complete=%v reason=%q events=%v", fr.Complete, fr.Reason, fr.Events)
	}
	sawNew := fanotifyHasRel(fr.Events, repo, "newdir/file.txt")
	sawDeep := fanotifyHasRel(fr.Events, repo, "newdir/nested/deep.txt")
	t.Logf("complete=%v reason=%q new=%v deep=%v events=%v", fr.Complete, fr.Reason, sawNew, sawDeep, fr.Events)
	if !fr.Complete {
		if fr.Reason != "new_directory" {
			t.Fatalf("reason=%q events=%v; a missed open under a new directory must be incomplete (new_directory), not a silent complete trace", fr.Reason, fr.Events)
		}
		return
	}
	if !sawNew || !sawDeep {
		t.Fatalf("complete observation missed files under a directory created during the run: newdir/file.txt=%v nested=%v events=%v", sawNew, sawDeep, fr.Events)
	}
}

// A directory created, used, and removed before the helper returns must not
// leave a complete trace: a post-walk alone no longer sees the directory.
func TestFanotifyRemovedNewDirectoryNotSilentlyComplete(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "existing.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	script := `
set -eu
repo=$1
exec 3<"$repo/existing.txt"
mkdir "$repo/gone"
echo data > "$repo/gone/file.txt"
exec 4<"$repo/gone/file.txt"
exec 4<&-
rm "$repo/gone/file.txt"
rmdir "$repo/gone"
sleep 0.5
`
	fr := linuxFanotifyObserve([]string{"/bin/sh", "-c", script, "sh", repo}, repo)
	if fr.Reason == "fanotify_init" || fr.Reason == "fanotify_mark" {
		t.Skipf("fanotify did not run (%s); this test needs CAP_SYS_ADMIN", fr.Reason)
	}
	if !fanotifyHasRel(fr.Events, repo, "existing.txt") {
		t.Fatalf("pre-existing open missing: complete=%v reason=%q events=%v", fr.Complete, fr.Reason, fr.Events)
	}
	t.Logf("complete=%v reason=%q gone=%v events=%v", fr.Complete, fr.Reason, fanotifyHasRel(fr.Events, repo, "gone/file.txt"), fr.Events)
	if !fr.Complete {
		if fr.Reason != "new_directory" {
			t.Fatalf("reason=%q events=%v; a directory created and removed during the run must be incomplete (new_directory)", fr.Reason, fr.Events)
		}
		return
	}
	if !fanotifyHasRel(fr.Events, repo, "gone/file.txt") {
		t.Fatalf("complete observation missed a file under a directory that was created and removed during the run: events=%v", fr.Events)
	}
}

// A directory moved in from outside the repository is not an inode we marked.
// Opens inside it must not be a complete trace.
func TestFanotifyMovedInDirectoryNotSilentlyComplete(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "existing.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	script := `
set -eu
repo=$1
outside=$2
mkdir "$outside/incoming"
echo data > "$outside/incoming/file.txt"
exec 3<"$repo/existing.txt"
mv "$outside/incoming" "$repo/movedin"
exec 4<"$repo/movedin/file.txt"
sleep 0.5
`
	fr := linuxFanotifyObserve([]string{"/bin/sh", "-c", script, "sh", repo, outside}, repo)
	if fr.Reason == "fanotify_init" || fr.Reason == "fanotify_mark" {
		t.Skipf("fanotify did not run (%s); this test needs CAP_SYS_ADMIN", fr.Reason)
	}
	if !fanotifyHasRel(fr.Events, repo, "existing.txt") {
		t.Fatalf("pre-existing open missing: complete=%v reason=%q events=%v", fr.Complete, fr.Reason, fr.Events)
	}
	if !fr.Complete {
		if fr.Reason != "new_directory" {
			t.Fatalf("reason=%q events=%v; a directory moved into the repo must be incomplete (new_directory)", fr.Reason, fr.Events)
		}
		return
	}
	if !fanotifyHasRel(fr.Events, repo, "movedin/file.txt") {
		t.Fatalf("complete observation missed a file under a directory moved in during the run: events=%v", fr.Events)
	}
}

// A new file in a directory that was marked before the child starts is an
// immediate child. That open must still be observed and the run stays complete.
func TestFanotifyNewFileInMarkedDirectoryStillComplete(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "existing.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	script := `
set -eu
repo=$1
exec 3<"$repo/existing.txt"
echo data > "$repo/brandnew.txt"
exec 4<"$repo/brandnew.txt"
sleep 0.5
`
	fr := linuxFanotifyObserve([]string{"/bin/sh", "-c", script, "sh", repo}, repo)
	if fr.Reason == "fanotify_init" || fr.Reason == "fanotify_mark" {
		t.Skipf("fanotify did not run (%s); this test needs CAP_SYS_ADMIN", fr.Reason)
	}
	if !fr.Complete {
		t.Fatalf("new file in a pre-marked directory must stay complete, reason=%q events=%v", fr.Reason, fr.Events)
	}
	if !fanotifyHasRel(fr.Events, repo, "existing.txt") || !fanotifyHasRel(fr.Events, repo, "brandnew.txt") {
		t.Fatalf("missing opens: events=%v", fr.Events)
	}
}

func fanotifyHasRel(events []fanEvent, repo, rel string) bool {
	want := filepath.Clean(rel)
	repo = filepath.Clean(repo)
	realRepo, realErr := filepath.EvalSymlinks(repo)
	for _, e := range events {
		p := strings.TrimSuffix(filepath.Clean(e.Path), " (deleted)")
		if r, err := filepath.Rel(repo, p); err == nil && filepath.Clean(r) == want {
			return true
		}
		if realErr == nil {
			if r, err := filepath.Rel(realRepo, p); err == nil && filepath.Clean(r) == want {
				return true
			}
		}
	}
	return false
}

func TestPathWithinRepoRejectsSibling(t *testing.T) {
	if pathWithinRepo("/repo-other/file", "/repo") {
		t.Fatal("/repo-other matched /repo")
	}
	if pathWithinRepo("/repo-other", "/repo") {
		t.Fatal("/repo-other matched /repo")
	}
	if !pathWithinRepo("/repo/file", "/repo") {
		t.Fatal("child path should match")
	}
	if !pathWithinRepo("/repo", "/repo") {
		t.Fatal("repo root should match")
	}
}

func TestParseStatPPIDCommWithSpaces(t *testing.T) {
	ppid, ok := parseStatPPID("42 (a b c) S 99 1 1 0 0\n")
	if !ok || ppid != 99 {
		t.Fatalf("spaces: ppid=%d ok=%v", ppid, ok)
	}
	ppid, ok = parseStatPPID("42 (a) b) S 7 1\n")
	if !ok || ppid != 7 {
		t.Fatalf("paren: ppid=%d ok=%v", ppid, ok)
	}
}

func TestParentPIDCommWithSpaces(t *testing.T) {
	src := "/bin/sleep"
	if _, err := os.Stat(src); err != nil {
		src = "/usr/bin/sleep"
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "a b")
	if err := os.WriteFile(bin, data, 0755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	deadline := time.Now().Add(2 * time.Second)
	var ppid int
	var ok bool
	for time.Now().Before(deadline) {
		ppid, ok = parentPID(cmd.Process.Pid)
		if ok && ppid == os.Getpid() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !ok || ppid != os.Getpid() {
		t.Fatalf("ppid=%d ok=%v want %d", ppid, ok, os.Getpid())
	}
	inTree, unknown := pidInChildTree(cmd.Process.Pid, os.Getpid())
	if !inTree || unknown {
		t.Fatalf("inTree=%v unknown=%v", inTree, unknown)
	}
}

func TestParseFanotifyBufVanishedPIDIncomplete(t *testing.T) {
	const missing = 1 << 30
	if _, err := os.Stat("/proc/1073741824"); err == nil {
		t.Fatal("pid 1<<30 exists; cannot prove a vanished pid")
	}
	f, err := os.Open("/dev/null")
	if err != nil {
		t.Fatal(err)
	}
	// Dup, then close the os.File. The parser closes the dup. Leaving the
	// os.File to close the same number later reuses it onto the next test's pipe.
	dup, err := unix.Dup(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	meta := unix.FanotifyEventMetadata{
		Event_len: uint32(unsafe.Sizeof(unix.FanotifyEventMetadata{})),
		Mask:      unix.FAN_OPEN,
		Fd:        int32(dup),
		Pid:       missing,
	}
	events := map[string]fanEvent{}
	_, why := parseFanotifyBuf(unsafeBytes(meta), events, os.Getpid(), "/tmp/repo")
	if why != "unattributed_pid" {
		t.Fatalf("reason=%q events=%d; a vanished pid must not be dropped as unrelated", why, len(events))
	}
}

func TestRunChildIncompleteLargeOutputNoDeadlock(t *testing.T) {
	argv := []string{"/bin/sh", "-c", "dd if=/dev/zero bs=1024 count=1024 status=none; dd if=/dev/zero bs=1024 count=1024 status=none >&2"}
	done := make(chan fanResult, 1)
	go func() {
		done <- runChildIncomplete(argv, "fanotify_init")
	}()
	select {
	case fr := <-done:
		if fr.Complete {
			t.Fatal("large-output incomplete path was complete")
		}
		if fr.ExitCode != 0 {
			t.Fatalf("exit %d stderr=%d", fr.ExitCode, len(fr.ChildStderr))
		}
		if len(fr.ChildStdout) < 1024*1024 || len(fr.ChildStderr) < 1024*1024 {
			t.Fatalf("stdout=%d stderr=%d", len(fr.ChildStdout), len(fr.ChildStderr))
		}
	case <-time.After(8 * time.Second):
		t.Fatal("deadlock: incomplete run blocked on a full pipe")
	}
}

func TestEmitIncompleteRunLargeOutputNoDeadlock(t *testing.T) {
	argv := []string{"/bin/sh", "-c", "dd if=/dev/zero bs=1024 count=1024 status=none; dd if=/dev/zero bs=1024 count=1024 status=none >&2"}
	done := make(chan struct {
		out, errb []byte
		events    []string
		code      int
	}, 1)
	go func() {
		out, errb, events, code := emitIncompleteRun(argv)
		done <- struct {
			out, errb []byte
			events    []string
			code      int
		}{out, errb, events, code}
	}()
	select {
	case got := <-done:
		if got.code != 0 {
			t.Fatalf("exit %d", got.code)
		}
		if len(got.out) < 1024*1024 || len(got.errb) < 1024*1024 {
			t.Fatalf("stdout=%d stderr=%d", len(got.out), len(got.errb))
		}
		joined := ""
		for _, e := range got.events {
			joined += e
		}
		if !bytes.Contains([]byte(joined), []byte("incomplete")) {
			t.Fatalf("events %v", got.events)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("deadlock: emitIncompleteRun blocked on a full pipe")
	}
}

func TestRunChildIncompleteStillRuns(t *testing.T) {
	fr := runChildIncomplete([]string{"/bin/true"}, "fanotify_init")
	if fr.ExitCode != 0 {
		t.Fatalf("exit %d", fr.ExitCode)
	}
	if fr.Complete {
		t.Fatal("must be incomplete")
	}
}

func unsafeBytes(meta unix.FanotifyEventMetadata) []byte {
	sz := int(unsafe.Sizeof(meta))
	b := make([]byte, sz)
	copy(b, (*[1 << 20]byte)(unsafe.Pointer(&meta))[:sz])
	return b
}
