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

type SerialOnly struct {
	inner Observer
}

func (s *SerialOnly) Name() string { return s.inner.Name() }
func (s *SerialOnly) Probe(repoRoot string) error { return s.inner.Probe(repoRoot) }
func (s *SerialOnly) Run(ctx context.Context, cmd []string, dir string, env []string, repoRoot string) ([]model.Event, int, []byte, []byte, bool, []string, error) {
	return s.inner.Run(ctx, cmd, dir, env, repoRoot)
}
func (s *SerialOnly) Close() error { return s.inner.Close() }

func CgroupAttributionAvailable() bool {
	// v1: parallel only when cgroup attribution is actually available; default serial.
	return false
}

func Select(kind, helperPath, stracePath, repoRoot string) (Observer, error) {
	switch kind {
	case "fake":
		return NewFake(), nil
	case "strace":
		return NewStrace(stracePath), nil
	case "fanotify-helper":
		return NewFanotifyHelper(helperPath)
	case "auto":
		if h, err := NewFanotifyHelper(helperPath); err == nil && h.Probe(repoRoot) == nil {
			return h, nil
		}
		s := NewStrace(stracePath)
		if s.Probe(repoRoot) == nil {
			return s, nil
		}
		return NewFake(), nil
	default:
		s := NewStrace(stracePath)
		if s.Probe(repoRoot) == nil {
			return s, nil
		}
		return NewFake(), nil
	}
}

func CommandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}