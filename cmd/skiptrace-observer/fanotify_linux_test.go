//go:build linux

package main

import (
	"testing"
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
	ov, fail := parseFanotifyBuf(buf, events, 1, "/tmp/repo")
	if fail || !ov {
		t.Fatalf("overflow=%v fail=%v", ov, fail)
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