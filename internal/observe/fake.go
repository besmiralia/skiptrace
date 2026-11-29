package observe

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/besmiralia/skiptrace/internal/model"
)

// FakeObserver records file reads by wrapping common test commands with a shell
// that echoes reads — used when kernel observers are unavailable. For unit tests,
// inject events directly via FakeObserver.SetScript.
type FakeObserver struct {
	mu     sync.Mutex
	script map[string][]model.Event // keyed by argv join
}

func NewFake() *FakeObserver {
	return &FakeObserver{script: map[string][]model.Event{}}
}

func (f *FakeObserver) Name() string { return "fake" }

func (f *FakeObserver) Probe(repoRoot string) error { return nil }

func (f *FakeObserver) SetScript(argvKey string, events []model.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.script[argvKey] = events
}

func (f *FakeObserver) Run(ctx context.Context, cmd []string, dir string, env []string, repoRoot string) ([]model.Event, int, []byte, []byte, bool, []string, error) {
	key := strings.Join(cmd, "\x00")
	f.mu.Lock()
	script, ok := f.script[key]
	f.mu.Unlock()

	var events []model.Event
	if ok {
		events = append(events, script...)
	} else {
		// Best-effort: walk argv for file paths under repo
		for _, a := range cmd {
			if filepath.IsAbs(a) && strings.HasPrefix(a, repoRoot) {
				events = append(events, model.Event{Kind: "open", Path: a})
			}
		}
	}

	c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
	c.Dir = dir
	c.Env = env
	var stdout, stderr strings.Builder
	c.Stdout = &stdout
	c.Stderr = &stderr
	err := c.Run()
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else if ctx.Err() != nil {
			exitCode = 1
		} else {
			exitCode = 1
		}
	}
	complete := true
	if os.Getenv("SKIPTRACE_FAKE_INCOMPLETE") == "1" {
		complete = false
	}
	return events, exitCode, []byte(stdout.String()), []byte(stderr.String()), complete, []string{"fake_incomplete"}, nil
}

func (f *FakeObserver) Close() error { return nil }

// WalkRepoOpen simulates observing a file read (for harness tests).
func WalkRepoOpen(repoRoot, rel string) model.Event {
	abs := filepath.Join(repoRoot, rel)
	return model.Event{Kind: "open", Path: abs}
}

func FileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}