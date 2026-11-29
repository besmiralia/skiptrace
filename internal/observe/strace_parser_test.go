package observe

import (
	"path/filepath"
	"testing"
)

func TestStraceParserOpenatDirFD(t *testing.T) {
	root := filepath.Clean("/work/repo")
	p := newStraceParser(root)
	p.handleLine(`1001 openat(AT_FDCWD, "pkg", O_RDONLY|O_DIRECTORY) = 3`)
	ev := p.handleLine(`1001 openat(3, "a.go", O_RDONLY) = 4`)
	if len(ev) != 1 {
		t.Fatalf("events=%d unparsed=%d", len(ev), p.unparsed)
	}
	want := filepath.Join(root, "pkg", "a.go")
	if ev[0].Path != want {
		t.Fatalf("path %q want %q", ev[0].Path, want)
	}
}

func TestStraceParserUnknownDirFDIncomplete(t *testing.T) {
	p := newStraceParser("/work/repo")
	// A resolved open keeps gotFile true. The old parser dropped the unknown
	// relative openat without unparsed or incomplete, so observationComplete stayed true.
	p.handleLine(`1001 openat(AT_FDCWD, "/work/repo/b.go", O_RDONLY) = 3`)
	ev := p.handleLine(`1001 openat(99, "a.go", O_RDONLY) = 4`)
	if len(ev) != 0 {
		t.Fatalf("unknown dirfd emitted %+v", ev)
	}
	if p.unparsed == 0 && len(p.incomplete) == 0 {
		t.Fatal("unknown relative dirfd left the trace complete")
	}
	if p.observationComplete() {
		t.Fatal("unresolved relative openat must not be stored")
	}
}

func TestStraceParserDirFDIsPerPID(t *testing.T) {
	p := newStraceParser("/work/repo")
	p.handleLine(`1001 openat(AT_FDCWD, "/work/repo/pkg", O_RDONLY|O_DIRECTORY) = 3`)
	ev := p.handleLine(`2002 openat(3, "a.go", O_RDONLY) = 4`)
	if len(ev) != 0 {
		t.Fatalf("cross-pid dirfd resolved to %q", ev[0].Path)
	}
	if p.observationComplete() {
		t.Fatal("another process's dirfd must not resolve a relative path")
	}
}

func TestStraceParserResumedOpenatUsesPendingDirFD(t *testing.T) {
	p := newStraceParser("/work/repo")
	p.handleLine(`1001 openat(AT_FDCWD, "/work/repo/pkg", O_RDONLY|O_DIRECTORY) = 3`)
	p.handleLine(`1001 openat(3, "a.go", O_RDONLY) <unfinished ...>`)
	ev := p.handleLine(`1001 <... openat resumed> "a.go", O_RDONLY) = 4`)
	if len(ev) != 1 {
		t.Fatalf("events=%d unparsed=%d incomplete=%v", len(ev), p.unparsed, p.incomplete)
	}
	want := "/work/repo/pkg/a.go"
	if ev[0].Path != want {
		t.Fatalf("path %q want %q (resumed openat must not assume AT_FDCWD)", ev[0].Path, want)
	}
}

func TestStraceParserResumedRelativeWithoutDirFDIncomplete(t *testing.T) {
	p := newStraceParser("/work/repo")
	p.handleLine(`1001 openat(AT_FDCWD, "/work/repo/b.go", O_RDONLY) = 3`)
	ev := p.handleLine(`1001 <... openat resumed> "a.go", O_RDONLY) = 4`)
	if len(ev) != 0 {
		t.Fatalf("resumed relative openat without dirfd emitted %+v", ev)
	}
	if p.observationComplete() {
		t.Fatal("resumed relative openat without a dirfd must not be stored")
	}
}

func TestStraceParserPIDPrefix(t *testing.T) {
	p := newStraceParser("/cwd")
	ev := p.handleLine(`4242 execve("/usr/bin/go", ["go", "test"], 0x...) = 0`)
	if len(ev) != 1 || ev[0].Kind != "exec" {
		t.Fatalf("exec event %+v", ev)
	}
}

func TestStraceParserEpollIoUringStaysComplete(t *testing.T) {
	p := newStraceParser("/work/repo")
	p.handleLine(`1001 openat(AT_FDCWD, "/work/repo/app.js", O_RDONLY) = 4`)
	// Node's libuv epoll ring: entries 256, IORING_SETUP_NO_SQARRAY (0x10000).
	p.handleLine(`1001 io_uring_setup(256, {flags=0x10000, sq_entries=256}) = 5`)
	if !p.observationComplete() {
		t.Fatalf("epoll io_uring ring marked incomplete: %v", p.incomplete)
	}
}

func TestStraceParserSQPOLLIoUringIsIncomplete(t *testing.T) {
	p := newStraceParser("/work/repo")
	p.handleLine(`1001 openat(AT_FDCWD, "/work/repo/app.js", O_RDONLY) = 4`)
	p.handleLine(`1001 io_uring_setup(64, {flags=0x10002, sq_entries=64}) = 5`)
	if p.observationComplete() {
		t.Fatal("SQPOLL io_uring ring must not be stored")
	}
}

func TestStraceParserUnparsedIoUringFlagsAreIncomplete(t *testing.T) {
	p := newStraceParser("/work/repo")
	p.handleLine(`1001 openat(AT_FDCWD, "/work/repo/app.js", O_RDONLY) = 4`)
	p.handleLine(`1001 io_uring_setup(64, {flags=IORING_SETUP_SQPOLL, sq_entries=64}) = 5`)
	if p.observationComplete() {
		t.Fatal("unparsed io_uring flags must not be stored")
	}
}

func TestStraceParserUnfinishedResumed(t *testing.T) {
	p := newStraceParser("/tmp/proj")
	p.handleLine(`55 openat(AT_FDCWD, "x.go", O_RDONLY) <unfinished ...>`)
	ev := p.handleLine(`55 <... openat resumed> "x.go", O_RDONLY) = 3`)
	if len(ev) != 1 {
		t.Fatalf("expected resumed open, unparsed=%d events=%d", p.unparsed, len(ev))
	}
}
