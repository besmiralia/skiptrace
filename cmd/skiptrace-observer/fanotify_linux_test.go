//go:build linux

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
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
