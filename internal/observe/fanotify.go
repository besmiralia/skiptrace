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
	"strings"
	"sync"

	"github.com/besmiralia/skiptrace/internal/model"
)

// FanotifyHelper wraps cmd/skiptrace-observer when installed with cap_sys_admin+ep.
type FanotifyHelper struct {
	path string
}

func NewFanotifyHelper(path string) (*FanotifyHelper, error) {
	if path == "" {
		path = "/usr/libexec/skiptrace/skiptrace-observer"
	}
	return &FanotifyHelper{path: path}, nil
}

func (h *FanotifyHelper) Name() string { return "fanotify-helper" }

func (h *FanotifyHelper) Probe(repoRoot string) error {
	if _, err := os.Stat(h.path); err != nil {
		return fmt.Errorf("helper missing: %w", err)
	}
	c := exec.Command(h.path, "--probe", repoRoot)
	out, err := c.CombinedOutput()
	if err != nil {
		return fmt.Errorf("helper probe: %w: %s", err, out)
	}
	return nil
}

const stEventPrefix = "STEVENT "

func (h *FanotifyHelper) Run(ctx context.Context, cmd []string, dir string, env []string, repoRoot string) ([]model.Event, int, []byte, []byte, bool, []string, error) {
	helper := exec.CommandContext(ctx, h.path, "--run", "--repo", repoRoot)
	helper.Dir = dir
	helper.Env = env
	args := strings.Join(cmd, "\x00")
	helper.Stdin = strings.NewReader(args + "\n")

	stdoutPipe, err := helper.StdoutPipe()
	if err != nil {
		return nil, 1, nil, nil, false, []string{"helper_start"}, err
	}
	stderrPipe, err := helper.StderrPipe()
	if err != nil {
		return nil, 1, nil, nil, false, []string{"helper_start"}, err
	}
	if err := helper.Start(); err != nil {
		return nil, 1, nil, nil, false, []string{"helper_start"}, err
	}

	var childStdout bytes.Buffer
	var helperStderr bytes.Buffer
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(io.MultiWriter(os.Stdout, &childStdout), stdoutPipe)
	}()
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderrPipe)
		sc.Buffer(make([]byte, 64*1024), 10*1024*1024)
		for sc.Scan() {
			line := sc.Text()
			helperStderr.WriteString(line)
			helperStderr.WriteByte('\n')
			if isHelperProtocolLine(line) {
				continue
			}
			_, _ = os.Stderr.WriteString(line)
			_, _ = os.Stderr.Write([]byte("\n"))
		}
	}()
	err = helper.Wait()
	wg.Wait()
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
		}
	}

	childErr, events, complete, incomplete := parseHelperProtocol(helperStderr.Bytes(), repoRoot)
	return events, exitCode, childStdout.Bytes(), childErr, complete, incomplete, nil
}

func isHelperProtocolLine(line string) bool {
	if strings.HasPrefix(line, "STEVENT") {
		return true
	}
	return strings.Contains(line, stEventPrefix)
}

func parseHelperProtocol(stderr []byte, repoRoot string) (childStderr []byte, events []model.Event, complete bool, incomplete []string) {
	complete = true
	var child bytes.Buffer
	for _, line := range strings.Split(string(stderr), "\n") {
		if line == "" {
			continue
		}
		// A glued or truncated STEVENT is not a finished event. Later lines
		// must not keep the trace complete after one was dropped.
		if strings.HasPrefix(line, "STEVENT") && !strings.HasPrefix(line, stEventPrefix) {
			complete = false
			incomplete = append(incomplete, "partial_stevent")
			continue
		}
		if idx := strings.Index(line, stEventPrefix); idx > 0 {
			complete = false
			incomplete = append(incomplete, "glued_stevent")
			continue
		}
		if strings.HasPrefix(line, stEventPrefix) {
			payload := strings.TrimPrefix(line, stEventPrefix)
			if strings.HasPrefix(payload, "incomplete ") {
				complete = false
				incomplete = append(incomplete, strings.TrimPrefix(payload, "incomplete "))
				continue
			}
			if strings.HasPrefix(payload, "open ") {
				p := strings.TrimPrefix(payload, "open ")
				if !filepath.IsAbs(p) {
					p = filepath.Join(repoRoot, p)
				}
				events = append(events, model.Event{Kind: "open", Path: filepath.Clean(p)})
				continue
			}
			if strings.HasPrefix(payload, "dir ") {
				p := strings.TrimPrefix(payload, "dir ")
				if !filepath.IsAbs(p) {
					p = filepath.Join(repoRoot, p)
				}
				events = append(events, model.Event{Kind: "dir", Path: filepath.Clean(p)})
				continue
			}
			complete = false
			incomplete = append(incomplete, "unknown_stevent")
			continue
		}
		child.WriteString(line)
		child.WriteByte('\n')
	}
	if len(events) == 0 && complete {
		complete = false
		incomplete = append(incomplete, "no_events")
	}
	return child.Bytes(), events, complete, incomplete
}

func (h *FanotifyHelper) Close() error { return nil }

func FanotifyIntegrationEnabled() bool {
	path := "/usr/libexec/skiptrace/skiptrace-observer"
	if p := os.Getenv("SKIPTRACE_OBSERVER"); p != "" {
		path = p
	}
	h, err := NewFanotifyHelper(path)
	if err != nil {
		return false
	}
	return h.Probe(os.TempDir()) == nil
}
