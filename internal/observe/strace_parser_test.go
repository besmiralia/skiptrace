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
	ev := p.handleLine(`1001 openat(99, "a.go", O_RDONLY) = 4`)
	if len(ev) != 0 && p.unparsed == 0 {
		t.Fatal("unknown dirfd should unparsed or empty")
	}
}

func TestStraceParserPIDPrefix(t *testing.T) {
	p := newStraceParser("/cwd")
	ev := p.handleLine(`4242 execve("/usr/bin/go", ["go", "test"], 0x...) = 0`)
	if len(ev) != 1 || ev[0].Kind != "exec" {
		t.Fatalf("exec event %+v", ev)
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