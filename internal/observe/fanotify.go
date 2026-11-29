package observe

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/besmiralia/skiptrace/internal/model"
)

// FanotifyHelper wraps cmd/skiptrace-observer when installed with cap_sys_admin+ep.
type FanotifyHelper struct {
	path   string
	cmd    *exec.Cmd
	stdin  *strings.Builder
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
	// Run --probe if the helper supports it; otherwise try executing with no args briefly.
	c := exec.Command(h.path, "--probe", repoRoot)
	out, err := c.CombinedOutput()
	if err != nil {
		return fmt.Errorf("helper probe: %w: %s", err, out)
	}
	return nil
}

func (h *FanotifyHelper) Run(ctx context.Context, cmd []string, dir string, env []string, repoRoot string) ([]model.Event, int, []byte, []byte, bool, []string, error) {
	// Delegate to embedded helper protocol client when helper is running.
	// v1: if helper cannot start, mark incomplete (fail closed).
	helper := exec.CommandContext(ctx, h.path, "--run", "--repo", repoRoot)
	helper.Dir = dir
	helper.Env = env
	args := strings.Join(cmd, "\x00")
	helper.Stdin = strings.NewReader(args + "\n")

	var outBuf, errBuf strings.Builder
	helper.Stdout = &outBuf
	helper.Stderr = &errBuf

	if err := helper.Start(); err != nil {
		return nil, 1, nil, nil, false, []string{"helper_start"}, err
	}
	err := helper.Wait()
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
		}
	}

	events, complete, incomplete := parseHelperEvents(outBuf.String(), repoRoot)
	if !complete {
		return events, exitCode, []byte(errBuf.String()), []byte(errBuf.String()), false, incomplete, nil
	}
	stdout := []byte(errBuf.String()) // command output forwarded on stderr in helper protocol v1 stub
	return events, exitCode, stdout, []byte(errBuf.String()), complete, incomplete, nil
}

func parseHelperEvents(out, repoRoot string) ([]model.Event, bool, []string) {
	var events []model.Event
	complete := true
	var incomplete []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "incomplete ") {
			complete = false
			incomplete = append(incomplete, strings.TrimPrefix(line, "incomplete "))
		}
		if strings.HasPrefix(line, "overflow") {
			complete = false
			incomplete = append(incomplete, "overflow")
		}
		if strings.HasPrefix(line, "open ") {
			p := strings.TrimPrefix(line, "open ")
			if !filepath.IsAbs(p) {
				p = filepath.Join(repoRoot, p)
			}
			events = append(events, model.Event{Kind: "open", Path: p})
		}
		if strings.HasPrefix(line, "dir ") {
			p := strings.TrimPrefix(line, "dir ")
			if !filepath.IsAbs(p) {
				p = filepath.Join(repoRoot, p)
			}
			events = append(events, model.Event{Kind: "dir", Path: p})
		}
	}
	return events, complete, incomplete
}

func (h *FanotifyHelper) Close() error {
	if h.cmd != nil && h.cmd.Process != nil {
		_ = h.cmd.Process.Kill()
	}
	return nil
}

// Build tag integration tests in fanotify_linux_test.go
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