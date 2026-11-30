// Package node splits test commands that use Node's test runner.
//
// The strategy covers node --test on JavaScript and TypeScript, and
// npm/pnpm/yarn test scripts that run that way, plus a workspace split when
// the command runs every workspace. JavaScript and TypeScript share Node's
// test runner, so they are one strategy.
package node

import (
	"context"

	"github.com/besmiralia/skiptrace/internal/cmdsplit"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

// New is the Node strategy. The factory in internal/expand is the caller.
func New() strategy.Strategy { return nodeStrategy{} }

type nodeStrategy struct{}

func (nodeStrategy) ID() string { return "node" }

// Applies reports whether argv is a Node test command this package recognizes.
// It looks at argv only. Commands that are recognized but will not be split,
// such as node --test --watch, still apply.
func (nodeStrategy) Applies(argv []string) bool {
	if appliesNode(argv) {
		return true
	}
	_, ok := parsePM(argv)
	return ok
}

func (nodeStrategy) Expand(ctx context.Context, repoRoot string, cmd model.Command) ([]model.Command, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := expand(ctx, repoRoot, cmd)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return []model.Command{cmd}, nil
	}
	if len(out) < 2 {
		return []model.Command{cmd}, nil
	}
	cmdsplit.Sort(out)
	return out, nil
}

func expand(ctx context.Context, repoRoot string, cmd model.Command) ([]model.Command, error) {
	if len(cmd.Argv) == 0 {
		return nil, errPass
	}
	if appliesNode(cmd.Argv) {
		return expandNode(ctx, repoRoot, cmd)
	}
	pm, ok := parsePM(cmd.Argv)
	if !ok {
		return nil, errPass
	}
	return expandPM(ctx, repoRoot, cmd, pm)
}
