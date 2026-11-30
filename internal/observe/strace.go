package observe

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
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
	c.Stdout = io.MultiWriter(os.Stdout, &stdout)
	c.Stderr = io.MultiWriter(os.Stderr, &stderr)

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
	complete := parser.observationComplete()
	var incomplete []string
	if parser.unparsed > 0 {
		incomplete = append(incomplete, "unparsed_trace_line")
	}
	incomplete = append(incomplete, parser.incomplete...)
	if !parser.gotFile {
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
