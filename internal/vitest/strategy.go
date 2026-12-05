// Package vitest selects test files inside one Vitest process.
//
// The engine owns the store and the skip decision. This package recognizes
// vitest commands, lists the test files, and reads the per-file report.
package vitest

import (
	"context"

	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

// New is the Vitest selector. The factory in internal/expand is the caller.
func New() strategy.Strategy { return selector{} }

type selector struct{}

func (selector) ID() string { return "vitest" }

func (selector) Applies(argv []string) bool { return false }

func (selector) Expand(ctx context.Context, repoRoot string, cmd model.Command) ([]model.Command, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return []model.Command{cmd}, nil
}

func (selector) Select(ctx context.Context, repoRoot string, cmd model.Command) (strategy.FileRun, bool, error) {
	if err := ctx.Err(); err != nil {
		return strategy.FileRun{}, false, err
	}
	return strategy.FileRun{}, false, nil
}

func (selector) Collect(reportPath string) (map[string]strategy.FileFacts, bool) {
	return nil, false
}
