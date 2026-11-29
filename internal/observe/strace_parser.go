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
	rePIDLine    = regexp.MustCompile(`^(\d+)\s+`)
	reOpenAtFull = regexp.MustCompile(`(?i)^\d+\s+openat(?:2)?\(([^,]+),\s*"((?:\\.|[^"\\])*)"`)
	reOpenFull   = regexp.MustCompile(`(?i)^\d+\s+open\("((?:\\.|[^"\\])*)"`)
	reOpenAtEq   = regexp.MustCompile(`(?i)^\d+\s+openat(?:2)?\([^)]+\)\s*=\s*(-?\d+)`)
	reOpenEq     = regexp.MustCompile(`(?i)^\d+\s+open\("(?:\\.|[^"\\])*"\)\s*=\s*(-?\d+)`)
	reExecFull   = regexp.MustCompile(`^(\d+)\s+execve\("((?:\\.|[^"\\])*)"`)
	reChdirFull  = regexp.MustCompile(`(?i)^\d+\s+(?:chdir|fchdir)\((?:"((?:\\.|[^"\\])*)"|(-?\d+))`)
	reUnfinished = regexp.MustCompile(`<\s*unfinished\s+\.\.\.\s*>`)
	reResumed    = regexp.MustCompile(`<\s*\.\.\.\s+(\w+)`)
	reResumedOpenAt = regexp.MustCompile(`(?i)<\.\.\.\s+openat(?:2)?\s+resumed>\s*"((?:\\.|[^"\\])*)"`)
	reSuffixEq   = regexp.MustCompile(`=\s*(-?\d+)\s*$`)
	reIoUring    = regexp.MustCompile(`io_uring_setup`)
)

type straceParser struct {
	cwd        map[int]string
	dirFD      map[int]string
	unparsed   int
	gotFile    bool
	incomplete []string
	childCwd   string
	pending    map[int]string // pid -> partial syscall line
}

func newStraceParser(initialCwd string) *straceParser {
	return &straceParser{
		cwd:      map[int]string{0: initialCwd},
		dirFD:    map[int]string{},
		childCwd: initialCwd,
		pending:  map[int]string{},
	}
}

var reBracketPID = regexp.MustCompile(`^\[pid (\d+)\]`)

func stripStraceLine(line string) string {
	if m := reBracketPID.FindStringSubmatch(line); len(m) >= 2 {
		return strings.TrimSpace(line[len(m[0]):])
	}
	return line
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

func (p *straceParser) resolve(pid int, path string, dirfd int, requireBase bool) (string, bool) {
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
		d, ok := p.dirFD[dirfd]
		if !ok {
			if requireBase {
				return "", false
			}
		} else {
			base = d
		}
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
	if m := reResumedOpenAt.FindStringSubmatch(line); len(m) >= 2 && reResumed.MatchString(line) {
		pid := p.pidFromLine(line)
		path := unescapeStrace(m[1])
		abs, ok := p.resolve(pid, path, unixATFDCWD, false)
		if ok {
			p.gotFile = true
			return []model.Event{{Kind: "open", Path: abs}}
		}
		p.unparsed++
		return nil
	}
	if strings.Contains(line, "<...") && reResumed.MatchString(line) {
		pid := p.pidFromLine(line)
		if frag, ok := p.pending[pid]; ok {
			delete(p.pending, pid)
			line = frag + " ) = 0"
		}
	}
	if reUnfinished.MatchString(line) {
		pid := p.pidFromLine(line)
		if pid != 0 {
			p.pending[pid] = strings.TrimSuffix(line, " <unfinished ...>")
		}
		return nil
	}
	var ev []model.Event
	if reIoUring.MatchString(line) {
		p.incomplete = append(p.incomplete, "io_uring")
	}
	if m := reChdirFull.FindStringSubmatch(line); len(m) >= 2 {
		if m[1] != "" {
			abs, ok := p.resolve(pid, unescapeStrace(m[1]), unixATFDCWD, false)
			if ok {
				p.cwd[pid] = abs
				if pid == p.pidFromLine(line) {
					p.childCwd = abs
				}
			}
		} else if m[2] != "" {
			fd, err := strconv.Atoi(m[2])
			if err == nil {
				if d, ok := p.dirFD[fd]; ok {
					p.cwd[pid] = d
					p.childCwd = d
				}
			}
		}
	}
	if m := reOpenAtFull.FindStringSubmatch(line); len(m) >= 3 {
		dirfd, ok := parseDirFD(m[1])
		if !ok {
			p.unparsed++
		} else {
			path := unescapeStrace(m[2])
			abs, rok := p.resolve(pid, path, dirfd, dirfd != unixATFDCWD)
			if rok {
				p.gotFile = true
				ev = append(ev, model.Event{Kind: "open", Path: abs})
				if mEq := reSuffixEq.FindStringSubmatch(line); len(mEq) >= 2 {
					fd, _ := strconv.Atoi(mEq[1])
					if fd >= 0 && dirModeFromLine(line) {
						p.dirFD[fd] = abs
					}
				}
			} else if dirfd == unixATFDCWD || filepath.IsAbs(path) {
				p.unparsed++
			}
		}
	}
	if m := reOpenFull.FindStringSubmatch(line); len(m) >= 2 {
		abs, ok := p.resolve(pid, unescapeStrace(m[1]), unixATFDCWD, false)
		if ok {
			p.gotFile = true
			ev = append(ev, model.Event{Kind: "open", Path: abs})
		}
	}
	if m := reOpenAtEq.FindStringSubmatch(line); len(m) >= 2 {
		fd, _ := strconv.Atoi(m[1])
		if fd >= 0 {
			if m2 := reOpenAtFull.FindStringSubmatch(line); len(m2) >= 3 {
				dirfd, ok := parseDirFD(m2[1])
				if ok {
					if path, ok2 := p.resolve(pid, unescapeStrace(m2[2]), dirfd, false); ok2 {
						if info := dirModeFromLine(line); info {
							p.dirFD[fd] = path
						}
					}
				}
			}
		}
	}
	if m := reOpenEq.FindStringSubmatch(line); len(m) >= 2 {
		fd, _ := strconv.Atoi(m[1])
		if fd >= 0 {
			if m2 := reOpenFull.FindStringSubmatch(line); len(m2) >= 2 {
				if path, ok := p.resolve(pid, unescapeStrace(m2[1]), unixATFDCWD, false); ok {
					if dirModeFromLine(line) {
						p.dirFD[fd] = path
					}
				}
			}
		}
	}
	if m := reExecFull.FindStringSubmatch(line); len(m) >= 3 {
		abs := filepath.Clean(unescapeStrace(m[2]))
		p.gotFile = true
		ev = append(ev, model.Event{Kind: "exec", Path: abs})
		pid, _ := strconv.Atoi(m[1])
		if pid != 0 {
			p.childCwd = filepath.Dir(abs)
			p.cwd[pid] = p.childCwd
		}
	}
	return ev
}

func dirModeFromLine(line string) bool {
	l := strings.ToLower(line)
	return strings.Contains(l, "o_directory") || strings.Contains(l, "O_DIRECTORY")
}