package observe

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/besmiralia/skiptrace/internal/model"
)

type Strace struct {
	path string
}

func NewStrace(path string) *Strace {
	if path == "" {
		path = "strace"
	}
	return &Strace{path: path}
}

func (s *Strace) Name() string { return "strace" }

func (s *Strace) Probe(repoRoot string) error {
	if _, err := exec.LookPath(s.path); err != nil {
		return fmt.Errorf("strace not found: %w", err)
	}
	ctx := context.Background()
	c := exec.CommandContext(ctx, s.path, "-f", "--seccomp-bpf", "-qq", "-e", "trace=execve", "/bin/true")
	if err := c.Run(); err != nil {
		return fmt.Errorf("strace probe failed: %w", err)
	}
	return nil
}

var (
	reOpenAt  = regexp.MustCompile(`(?i)openat(?:2)?\([^,]+,\s*"([^"]*)"`)
	reOpen    = regexp.MustCompile(`(?i)open\("([^"]*)"`)
	reExec    = regexp.MustCompile(`execve\("([^"]*)"`)
	reChdir   = regexp.MustCompile(`(?i)(?:chdir|fchdir)\((?:"([^"]*)"|(-?\d+))`)
	reGetdent = regexp.MustCompile(`(?i)getdents`)
	reIoUring = regexp.MustCompile(`io_uring_setup`)
)

type straceParser struct {
	cwd        map[int]string
	dirFD      map[int]string // fd -> directory path (best-effort)
	unparsed   int
	gotFile    bool
	incomplete []string
	childCwd   string
}

func newStraceParser(initialCwd string) *straceParser {
	return &straceParser{
		cwd:      map[int]string{0: initialCwd},
		dirFD:    map[int]string{},
		childCwd: initialCwd,
	}
}

func (p *straceParser) pidFromLine(line string) int {
	if i := strings.Index(line, "["); i >= 0 {
		j := strings.Index(line[i+1:], "]")
		if j > 0 {
			if pid, err := strconv.Atoi(line[i+1 : i+1+j]); err == nil {
				return pid
			}
		}
	}
	return 0
}

func (p *straceParser) resolve(pid int, path string, dirfd int) string {
	if path == "" {
		return ""
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	base := p.cwd[pid]
	if base == "" {
		base = p.childCwd
	}
	if dirfd != unixATFDCWD && dirfd >= 0 {
		if d, ok := p.dirFD[dirfd]; ok {
			base = d
		}
	}
	return filepath.Clean(filepath.Join(base, path))
}

const unixATFDCWD = -100

func (p *straceParser) handleLine(line string) []model.Event {
	var ev []model.Event
	pid := p.pidFromLine(line)
	if reIoUring.MatchString(line) {
		p.incomplete = append(p.incomplete, "io_uring")
	}
	if m := reChdir.FindStringSubmatch(line); len(m) >= 2 {
		if m[1] != "" {
			abs := p.resolve(pid, m[1], unixATFDCWD)
			p.cwd[pid] = abs
			if pid == 0 || pid == 1 {
				p.childCwd = abs
			}
		}
	}
	if m := reOpenAt.FindStringSubmatch(line); len(m) >= 2 {
		path := unescapeStrace(m[1])
		abs := p.resolve(pid, path, unixATFDCWD)
		if abs != "" {
			p.gotFile = true
			ev = append(ev, model.Event{Kind: "open", Path: abs})
		} else {
			p.unparsed++
		}
	}
	if m := reOpen.FindStringSubmatch(line); len(m) >= 2 {
		abs := p.resolve(pid, unescapeStrace(m[1]), unixATFDCWD)
		if abs != "" {
			p.gotFile = true
			ev = append(ev, model.Event{Kind: "open", Path: abs})
		}
	}
	if m := reExec.FindStringSubmatch(line); len(m) >= 2 {
		abs := filepath.Clean(unescapeStrace(m[1]))
		p.gotFile = true
		ev = append(ev, model.Event{Kind: "exec", Path: abs})
	}
	return ev
}

func (s *Strace) Run(ctx context.Context, cmd []string, dir string, env []string, repoRoot string) ([]model.Event, int, []byte, []byte, bool, []string, error) {
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, 1, nil, nil, false, []string{"pipe"}, err
	}
	traceFD := 3
	straceArgs := []string{
		"-f", "--seccomp-bpf", "-qq", "-X", "raw", "-s", "65535",
		"-e", "trace=%file,%process,chdir,fchdir,io_uring_setup",
		"-e", "status=all",
		"-o", fmt.Sprintf("/proc/self/fd/%d", traceFD),
		"--",
	}
	straceArgs = append(straceArgs, cmd...)

	c := exec.CommandContext(ctx, s.path, straceArgs...)
	c.Dir = dir
	c.Env = env
	c.ExtraFiles = []*os.File{pw}
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr

	parser := newStraceParser(dir)
	var events []model.Event
	var mu sync.Mutex
	traceDone := make(chan struct{})

	go func() {
		defer close(traceDone)
		defer pr.Close()
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 1024*1024), 10*1024*1024)
		for sc.Scan() {
			line := sc.Text()
			for _, e := range parser.handleLine(line) {
				mu.Lock()
				events = append(events, e)
				mu.Unlock()
			}
		}
		if err := sc.Err(); err != nil {
			parser.incomplete = append(parser.incomplete, "trace_read_error")
		}
	}()

	if err := c.Start(); err != nil {
		pw.Close()
		pr.Close()
		return nil, 1, nil, nil, false, []string{"start"}, err
	}
	pw.Close()

	err = c.Wait()
	<-traceDone

	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
		}
	}
	complete := true
	var incomplete []string
	if parser.unparsed > 0 {
		complete = false
		incomplete = append(incomplete, "unparsed_trace_line")
	}
	incomplete = append(incomplete, parser.incomplete...)
	if !parser.gotFile {
		complete = false
		incomplete = append(incomplete, "empty_trace")
	}
	if ctx.Err() != nil {
		complete = false
		incomplete = append(incomplete, "timeout")
	}
	return events, exitCode, stdout.Bytes(), stderr.Bytes(), complete, incomplete, nil
}

func (s *Strace) Close() error { return nil }

func unescapeStrace(s string) string {
	s = strings.ReplaceAll(s, "\\n", "\n")
	s = strings.ReplaceAll(s, "\\t", "\t")
	s = strings.ReplaceAll(s, "\\\"", "\"")
	s = strings.ReplaceAll(s, "\\\\", "\\")
	return s
}

func StraceIntegrationEnabled() bool {
	s := NewStrace("strace")
	return s.Probe("") == nil
}

func copyOut(r io.Reader) []byte {
	b, _ := io.ReadAll(r)
	return b
}