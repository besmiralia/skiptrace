package observe

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/besmiralia/skiptrace/internal/model"
)

const (
	unixATFDCWD = -100
)

var (
	rePIDLine       = regexp.MustCompile(`^(\d+)\s+`)
	reOpenAtFull    = regexp.MustCompile(`(?i)^\d+\s+openat(?:2)?\(([^,]+),\s*"((?:\\.|[^"\\])*)"`)
	reOpenAtHead    = regexp.MustCompile(`(?i)openat(?:2)?\(([^,\)]+)`)
	reOpenFull      = regexp.MustCompile(`(?i)^\d+\s+open\("((?:\\.|[^"\\])*)"`)
	reOpenAtEq      = regexp.MustCompile(`(?i)^\d+\s+openat(?:2)?\([^)]+\)\s*=\s*(-?\d+)`)
	reOpenEq        = regexp.MustCompile(`(?i)^\d+\s+open\("(?:\\.|[^"\\])*"\)\s*=\s*(-?\d+)`)
	reExecFull      = regexp.MustCompile(`^(\d+)\s+execve\("((?:\\.|[^"\\])*)"`)
	reChdirFull     = regexp.MustCompile(`(?i)^\d+\s+(?:chdir|fchdir)\((?:"((?:\\.|[^"\\])*)"|(-?\d+))`)
	reUnfinished    = regexp.MustCompile(`<\s*unfinished\s+\.\.\.\s*>`)
	reResumed       = regexp.MustCompile(`<\s*\.\.\.\s+(\w+)`)
	reResumedOpenAt = regexp.MustCompile(`(?i)<\.\.\.\s+openat(?:2)?\s+resumed>\s*"((?:\\.|[^"\\])*)"`)
	reSuffixEq      = regexp.MustCompile(`=\s*(-?\d+)\s*$`)
	// flags= is numeric under strace -X raw (0x10000) and may be symbolic otherwise.
	reIoUringFlags = regexp.MustCompile(`io_uring_setup\([^,]+,\s*\{flags=(0x[0-9a-fA-F]+|\d+|[^,}]+)`)
)

// IORING_SETUP_SQPOLL is the ring libuv uses for file operations. Those opens
// never appear as openat, so strace cannot record them. Libuv's other ring
// (flags without this bit, entries 256) only batches epoll and leaves file
// opens on openat. Node 24 creates that epoll ring in every process.
const ioringSetupSQPOLL = 2

type straceParser struct {
	cwd        map[int]string
	dirFD      map[int]map[int]string // pid -> fd -> path; fds are not process-global
	unparsed   int
	gotFile    bool
	incomplete []string
	childCwd   string
	pending    map[int]string // pid -> partial syscall line
}

func newStraceParser(initialCwd string) *straceParser {
	return &straceParser{
		cwd:      map[int]string{0: initialCwd},
		dirFD:    map[int]map[int]string{},
		childCwd: initialCwd,
		pending:  map[int]string{},
	}
}

// observationComplete is the store gate: any unresolved relative path, or any
// other incomplete reason, means the trace must not be stored.
func (p *straceParser) observationComplete() bool {
	return p.unparsed == 0 && len(p.incomplete) == 0 && p.gotFile
}

func (p *straceParser) markUnresolved() {
	p.unparsed++
	p.incomplete = append(p.incomplete, "unresolved_relative")
}

func (p *straceParser) setDirFD(pid, fd int, path string) {
	if fd < 0 || path == "" {
		return
	}
	m, ok := p.dirFD[pid]
	if !ok {
		m = map[int]string{}
		p.dirFD[pid] = m
	}
	m[fd] = path
}

func (p *straceParser) getDirFD(pid, fd int) (string, bool) {
	m, ok := p.dirFD[pid]
	if !ok {
		return "", false
	}
	d, ok := m[fd]
	return d, ok
}

var reBracketPID = regexp.MustCompile(`^\[pid (\d+)\]`)

func stripStraceLine(line string) string {
	if m := reBracketPID.FindStringSubmatch(line); len(m) >= 2 {
		return strings.TrimSpace(line[len(m[0]):])
	}
	return line
}

// ioUringHidesOpens reports a ring that can submit file operations strace
// will not see as openat. A setup whose flags cannot be read fails closed.
func ioUringHidesOpens(line string) bool {
	if !strings.Contains(line, "io_uring_setup") {
		return false
	}
	m := reIoUringFlags.FindStringSubmatch(line)
	if len(m) < 2 {
		return true
	}
	flags, err := strconv.ParseUint(m[1], 0, 64)
	if err != nil {
		return true
	}
	return flags&ioringSetupSQPOLL != 0
}

func (p *straceParser) pidFromLine(line string) int {
	if m := reBracketPID.FindStringSubmatch(line); len(m) >= 2 {
		pid, _ := strconv.Atoi(m[1])
		return pid
	}
	if m := rePIDLine.FindStringSubmatch(line); len(m) >= 2 {
		pid, _ := strconv.Atoi(m[1])
		return pid
	}
	return 0
}

func parseDirFD(token string) (int, bool) {
	token = strings.TrimSpace(token)
	if token == "AT_FDCWD" {
		return unixATFDCWD, true
	}
	n, err := strconv.Atoi(token)
	if err != nil {
		return 0, false
	}
	if n == -100 || n == unixATFDCWD {
		return unixATFDCWD, true
	}
	return n, true
}

// resolve turns path into an absolute path. A relative path whose dirfd or
// cwd is unknown is unresolved: the caller must mark the trace incomplete.
func (p *straceParser) resolve(pid int, path string, dirfd int) (string, bool) {
	if path == "" {
		return "", false
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path), true
	}
	base := p.cwd[pid]
	if base == "" {
		base = p.childCwd
	}
	if dirfd != unixATFDCWD {
		if dirfd < 0 {
			return "", false
		}
		d, ok := p.getDirFD(pid, dirfd)
		if !ok {
			return "", false
		}
		base = d
	}
	if base == "" {
		return "", false
	}
	return filepath.Clean(filepath.Join(base, path)), true
}

func (p *straceParser) handleLine(raw string) []model.Event {
	line := strings.TrimSpace(stripStraceLine(raw))
	if line == "" {
		return nil
	}
	pid := p.pidFromLine(raw)
	if reUnfinished.MatchString(line) {
		p.pending[pid] = strings.TrimSpace(reUnfinished.ReplaceAllString(line, ""))
		return nil
	}
	if strings.Contains(line, "<...") && reResumed.MatchString(line) {
		frag := ""
		if f, ok := p.pending[pid]; ok {
			frag = f
			delete(p.pending, pid)
		}
		if ev, handled := p.handleResumedOpen(pid, line, frag); handled {
			return ev
		}
		if frag != "" {
			line = strings.TrimSpace(frag) + " ) = 0"
		}
	}
	var ev []model.Event
	if ioUringHidesOpens(line) {
		p.incomplete = append(p.incomplete, "io_uring")
	}
	if m := reChdirFull.FindStringSubmatch(line); len(m) >= 2 {
		if m[1] != "" {
			abs, ok := p.resolve(pid, unescapeStrace(m[1]), unixATFDCWD)
			if ok {
				p.cwd[pid] = abs
				p.childCwd = abs
			} else {
				p.markUnresolved()
			}
		} else if m[2] != "" {
			fd, err := strconv.Atoi(m[2])
			if err != nil {
				p.markUnresolved()
			} else if d, ok := p.getDirFD(pid, fd); ok {
				p.cwd[pid] = d
				p.childCwd = d
			} else {
				p.markUnresolved()
			}
		}
	}
	if m := reOpenAtFull.FindStringSubmatch(line); len(m) >= 3 {
		dirfd, ok := parseDirFD(m[1])
		path := unescapeStrace(m[2])
		if !ok {
			p.markUnresolved()
		} else if abs, rok := p.resolve(pid, path, dirfd); rok {
			p.gotFile = true
			ev = append(ev, model.Event{Kind: "open", Path: abs})
			if mEq := reSuffixEq.FindStringSubmatch(line); len(mEq) >= 2 {
				fd, _ := strconv.Atoi(mEq[1])
				if fd >= 0 {
					// Remember every fd. -X raw prints flags as numbers, so
					// O_DIRECTORY is not visible, but a later openat/fchdir
					// still needs the path. An fd we never saw stays unresolved.
					p.setDirFD(pid, fd, abs)
				}
			}
		} else {
			p.markUnresolved()
		}
	}
	if m := reOpenFull.FindStringSubmatch(line); len(m) >= 2 {
		abs, ok := p.resolve(pid, unescapeStrace(m[1]), unixATFDCWD)
		if ok {
			p.gotFile = true
			ev = append(ev, model.Event{Kind: "open", Path: abs})
		} else {
			p.markUnresolved()
		}
	}
	if m := reOpenAtEq.FindStringSubmatch(line); len(m) >= 2 {
		fd, _ := strconv.Atoi(m[1])
		if fd >= 0 {
			if m2 := reOpenAtFull.FindStringSubmatch(line); len(m2) >= 3 {
				dirfd, ok := parseDirFD(m2[1])
				if ok {
					if path, ok2 := p.resolve(pid, unescapeStrace(m2[2]), dirfd); ok2 {
						p.setDirFD(pid, fd, path)
					}
				}
			}
		}
	}
	if m := reOpenEq.FindStringSubmatch(line); len(m) >= 2 {
		fd, _ := strconv.Atoi(m[1])
		if fd >= 0 {
			if m2 := reOpenFull.FindStringSubmatch(line); len(m2) >= 2 {
				if path, ok := p.resolve(pid, unescapeStrace(m2[1]), unixATFDCWD); ok {
					p.setDirFD(pid, fd, path)
				}
			}
		}
	}
	if m := reExecFull.FindStringSubmatch(line); len(m) >= 3 {
		path := unescapeStrace(m[2])
		abs, ok := p.resolve(pid, path, unixATFDCWD)
		if !ok {
			p.markUnresolved()
		} else {
			p.gotFile = true
			ev = append(ev, model.Event{Kind: "exec", Path: abs})
			ep, _ := strconv.Atoi(m[1])
			if ep != 0 {
				p.childCwd = filepath.Dir(abs)
				p.cwd[ep] = p.childCwd
			}
		}
	}
	return ev
}

// handleResumedOpen resolves a resumed open/openat using the dirfd from the
// unfinished fragment. A relative path with no known dirfd is incomplete;
// it is not assumed to be AT_FDCWD.
func (p *straceParser) handleResumedOpen(pid int, line, frag string) ([]model.Event, bool) {
	sm := reResumed.FindStringSubmatch(line)
	if len(sm) < 2 {
		return nil, false
	}
	switch strings.ToLower(sm[1]) {
	case "open", "openat", "openat2":
	default:
		return nil, false
	}
	path := ""
	if m := reResumedOpenAt.FindStringSubmatch(line); len(m) >= 2 {
		path = unescapeStrace(m[1])
	}
	haveDir := false
	dirfd := unixATFDCWD
	if frag != "" {
		if hm := reOpenAtHead.FindStringSubmatch(frag); len(hm) >= 2 {
			if d, ok := parseDirFD(hm[1]); ok {
				dirfd = d
				haveDir = true
			}
		}
		if path == "" {
			if fm := reOpenAtFull.FindStringSubmatch(frag); len(fm) >= 3 {
				path = unescapeStrace(fm[2])
			}
		}
		if path == "" {
			if fm := reOpenFull.FindStringSubmatch(frag); len(fm) >= 2 {
				path = unescapeStrace(fm[1])
				haveDir = true
				dirfd = unixATFDCWD
			}
		}
	}
	if strings.ToLower(sm[1]) == "open" {
		haveDir = true
		dirfd = unixATFDCWD
	}
	if path == "" || (!filepath.IsAbs(path) && !haveDir) {
		p.markUnresolved()
		return nil, true
	}
	abs, ok := p.resolve(pid, path, dirfd)
	if !ok {
		p.markUnresolved()
		return nil, true
	}
	p.gotFile = true
	if eq := reSuffixEq.FindStringSubmatch(line); len(eq) >= 2 {
		fd, _ := strconv.Atoi(eq[1])
		if fd >= 0 {
			p.setDirFD(pid, fd, abs)
		}
	}
	return []model.Event{{Kind: "open", Path: abs}}, true
}
