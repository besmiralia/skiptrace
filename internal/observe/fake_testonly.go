//go:build skiptrace_fake

package observe

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/besmiralia/skiptrace/internal/model"
)

// FakeObserver is available only when built with -tags skiptrace_fake (unit tests).
type FakeObserver struct {
	mu     sync.Mutex
	script map[string][]model.Event
}

// Scripts registered here are visible to every FakeObserver, including the one
// observe.Select builds. Engine tests cannot reach that instance.
var (
	globalFakeMu      sync.Mutex
	globalFakeScripts map[string][]model.Event
)

// SetFakeScript registers events for an argv. The key matches FakeObserver.Run.
func SetFakeScript(argv []string, events []model.Event) {
	globalFakeMu.Lock()
	defer globalFakeMu.Unlock()
	if globalFakeScripts == nil {
		globalFakeScripts = map[string][]model.Event{}
	}
	globalFakeScripts[strings.Join(argv, "\x00")] = append([]model.Event(nil), events...)
}

// ClearFakeScripts drops every script registered with SetFakeScript.
func ClearFakeScripts() {
	globalFakeMu.Lock()
	defer globalFakeMu.Unlock()
	globalFakeScripts = nil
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
	if !ok {
		globalFakeMu.Lock()
		if s, hit := globalFakeScripts[key]; hit {
			script = append([]model.Event(nil), s...)
			ok = true
		}
		globalFakeMu.Unlock()
	}

	var events []model.Event
	if ok {
		events = append(events, script...)
	}

	c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
	c.Dir = dir
	c.Env = env
	var outBuf, errBuf strings.Builder
	c.Stdout = io.MultiWriter(os.Stdout, &outBuf)
	c.Stderr = io.MultiWriter(os.Stderr, &errBuf)
	runErr := c.Run()
	exitCode := 0
	if runErr != nil {
		if ee, ok := runErr.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else if ctx.Err() != nil {
			exitCode = 1
		} else {
			exitCode = 1
		}
	}
	complete := len(events) > 0
	var inc []string
	if !complete {
		complete = false
		inc = []string{"fake_no_script"}
	}
	if os.Getenv("SKIPTRACE_FAKE_INCOMPLETE") == "1" {
		complete = false
		inc = []string{"fake_incomplete"}
	}
	return events, exitCode, []byte(outBuf.String()), []byte(errBuf.String()), complete, inc, nil
}

func (f *FakeObserver) Close() error { return nil }

func newFakeObserver() Observer { return NewFake() }
