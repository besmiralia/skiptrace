package observe

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/besmiralia/skiptrace/internal/model"
)

// Incomplete runs the command but reports incomplete observation (fail closed).
type Incomplete struct {
	reason string
}

func NewIncomplete(reason string) *Incomplete {
	if reason == "" {
		reason = "observer_unavailable"
	}
	return &Incomplete{reason: reason}
}

func (n *Incomplete) Name() string { return "none" }

func (n *Incomplete) Probe(string) error {
	return &errProbe{msg: n.reason}
}

func (n *Incomplete) Run(ctx context.Context, cmd []string, dir string, env []string, repoRoot string) ([]model.Event, int, []byte, []byte, bool, []string, error) {
	c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
	c.Dir = dir
	c.Env = env
	var stdout, stderr strings.Builder
	c.Stdout = io.MultiWriter(os.Stdout, &stdout)
	c.Stderr = io.MultiWriter(os.Stderr, &stderr)
	err := c.Run()
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
		}
	}
	return nil, exitCode, []byte(stdout.String()), []byte(stderr.String()), false, []string{n.reason}, nil
}

func (n *Incomplete) Close() error { return nil }

type errProbe struct{ msg string }

func (e *errProbe) Error() string { return e.msg }
