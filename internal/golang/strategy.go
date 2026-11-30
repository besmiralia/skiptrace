package golang

import (
	"context"

	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

// New is the Go strategy. The factory in internal/expand is the only caller.
func New() strategy.Strategy { return goStrategy{} }

type goStrategy struct{}

func (goStrategy) ID() string { return "go" }

// Applies reports whether argv is a go test command this package can parse.
// An unknown flag is not owned here; Expand would leave it unchanged either way.
func (goStrategy) Applies(argv []string) bool {
	_, ok := ParseTest(argv)
	return ok
}

func (goStrategy) Expand(ctx context.Context, repoRoot string, cmd model.Command) ([]model.Command, error) {
	return Expand(ctx, repoRoot, cmd)
}
