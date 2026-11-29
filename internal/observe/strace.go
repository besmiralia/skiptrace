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
	reOpen    = regexp.MustCompile(`(?i)(openat|open)\([^)]*"([^"\\]*(?:\\.[^"\\]*)*)"`)
	reExec    = regexp.MustCompile(`execve\([^)]*"([^"\\]*(?:\\.[^"\\]*)*)"`)
	reGetdent = regexp.MustCompile(`(?i)getdents`)
	reIoUring = regexp.MustCompile(`io_uring_setup`)
)

func (s *Strace) Run(ctx context.Context, cmd []string, dir string, env []string, repoRoot string) ([]model.Event, int, []byte, []byte, bool, []string, error) {
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, 1, nil, nil, false, []string{"pipe"}, err
	}

	straceArgs := []string{
		"-f", "--seccomp-bpf", "-qq", "-X", "raw", "-xx", "-s", "65535",
		"-e", "trace=%file,%process,getdents64,getdents,chdir,fchdir,io_uring_setup",
		"-e", "status=all",
		"-o", "/proc/self/fd/" + fmt.Sprint(pr.Fd()),
		"--",
	}
	straceArgs = append(straceArgs, cmd...)

	c := exec.CommandContext(ctx, s.path, straceArgs...)
	c.Dir = dir
	c.Env = env
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr

	var wg sync.WaitGroup
	var events []model.Event
	var incomplete []string
	complete := true

	wg.Add(1)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 1024*1024), 10*1024*1024)
		for sc.Scan() {
			line := sc.Text()
			if reIoUring.MatchString(line) {
				complete = false
				incomplete = append(incomplete, "io_uring")
			}
			if reGetdent.MatchString(line) {
				// cannot always get path from getdents line; skip unless decode-fds available
				continue
			}
			if m := reOpen.FindStringSubmatch(line); len(m) >= 3 {
				p := unescapeStrace(m[2])
				if filepath.IsAbs(p) {
					events = append(events, model.Event{Kind: "open", Path: filepath.Clean(p)})
				}
			}
			if m := reExec.FindStringSubmatch(line); len(m) >= 2 {
				p := unescapeStrace(m[1])
				events = append(events, model.Event{Kind: "exec", Path: filepath.Clean(p)})
			}
		}
		_ = sc.Err()
	}()

	if err := c.Start(); err != nil {
		pw.Close()
		pr.Close()
		return nil, 1, nil, nil, false, []string{"start"}, err
	}
	_ = pr.Close()
	wg.Wait()
	_ = pw.Close()

	err = c.Wait()
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
		}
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

// Integrations use real strace when available.
func StraceIntegrationEnabled() bool {
	s := NewStrace("strace")
	return s.Probe("") == nil
}

// drain helper for tests
func copyOut(r io.Reader) []byte {
	b, _ := io.ReadAll(r)
	return b
}