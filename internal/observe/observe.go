package observe

import (
	"context"
	"os/exec"

	"github.com/besmiralia/skiptrace/internal/model"
)

type Observer interface {
	Name() string
	Probe(repoRoot string) error
	Run(ctx context.Context, cmd []string, dir string, env []string, repoRoot string) (events []model.Event, exitCode int, stdout, stderr []byte, complete bool, incomplete []string, err error)
	Close() error
}

func CgroupAttributionAvailable() bool {
	return false
}

// Select picks an observer. Fake is test-only (kind "fake"). Auto never uses FakeObserver.
func Select(kind, helperPath, stracePath, repoRoot string) (Observer, error) {
	switch kind {
	case "fake":
		if f := newFakeObserver(); f != nil {
			return f, nil
		}
		return NewIncomplete("fake_not_allowed"), nil
	case "strace":
		s := NewStrace(stracePath)
		if s.Probe(repoRoot) != nil {
			return NewIncomplete("strace_unavailable"), nil
		}
		return s, nil
	case "fanotify-helper":
		h, err := NewFanotifyHelper(helperPath)
		if err != nil {
			return NewIncomplete("helper_missing"), nil
		}
		if h.Probe(repoRoot) != nil {
			return NewIncomplete("helper_probe_failed"), nil
		}
		return h, nil
	case "auto":
		if h, err := NewFanotifyHelper(helperPath); err == nil && h.Probe(repoRoot) == nil {
			return h, nil
		}
		s := NewStrace(stracePath)
		if s.Probe(repoRoot) == nil {
			return s, nil
		}
		return NewIncomplete("observer_unavailable"), nil
	default:
		s := NewStrace(stracePath)
		if s.Probe(repoRoot) == nil {
			return s, nil
		}
		return NewIncomplete("observer_unavailable"), nil
	}
}

func CommandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}
