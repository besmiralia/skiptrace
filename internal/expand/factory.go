// Package expand is the factory that runs language strategies.
//
// A strategy lives in its own package and decides how that language splits a
// test command. This package does not parse argv. Adding a language means
// implementing strategy.Strategy and passing it to NewFactory from BuiltinFactory.
package expand

import (
	"context"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/plan"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

// Factory holds language strategies in priority order. The first strategy
// whose Applies is true owns the command. Later strategies are not asked,
// including when the owner leaves the command unchanged.
type Factory struct {
	strategies []strategy.Strategy
}

// NewFactory returns a factory that tries strategies in the order given.
func NewFactory(strategies ...strategy.Strategy) *Factory {
	out := make([]strategy.Strategy, 0, len(strategies))
	for _, s := range strategies {
		if s != nil {
			out = append(out, s)
		}
	}
	return &Factory{strategies: out}
}

// IDs lists the languages this factory can own, in selection order.
func (f *Factory) IDs() []string {
	if f == nil {
		return nil
	}
	ids := make([]string, len(f.strategies))
	for i, s := range f.strategies {
		ids[i] = s.ID()
	}
	return ids
}

// Commands expands every command. A parent that matches always_skip is left
// whole so it is not executed. A parent that matches always_run marks each
// expanded command to run, except one that kept the parent name (plan matches
// that name itself).
func (f *Factory) Commands(ctx context.Context, cfg *config.Config, repoRoot string, commands []model.Command) ([]model.Command, error) {
	if f == nil {
		return commands, nil
	}
	out := make([]model.Command, 0, len(commands))
	for _, cmd := range commands {
		run, skip := plan.Always(cmd, cfg)
		if skip && !run {
			out = append(out, cmd)
			continue
		}
		parts, err := f.expandOne(ctx, repoRoot, cmd)
		if err != nil {
			return nil, err
		}
		if run {
			for i := range parts {
				if parts[i].Name != cmd.Name {
					parts[i].ForceRun = true
				}
			}
		}
		out = append(out, parts...)
	}
	return out, nil
}

// FileSelector returns the first strategy that selects test files inside one
// process for this command. A selector with Owns is asked with the command's
// working directory, so an npm test script is read from that package and not
// from the process working directory. A selector without Owns is asked with
// Applies. The Node strategy does not implement this and still owns
// node --test.
func (f *Factory) FileSelector(repoRoot string, cmd model.Command) strategy.FileSelector {
	if f == nil {
		return nil
	}
	for _, s := range f.strategies {
		sel, ok := s.(strategy.FileSelector)
		if !ok {
			continue
		}
		if owner, ok := sel.(interface {
			Owns(repoRoot string, cmd model.Command) bool
		}); ok {
			if owner.Owns(repoRoot, cmd) {
				return sel
			}
			continue
		}
		if s.Applies(cmd.Argv) {
			return sel
		}
	}
	return nil
}

// TraceSelector returns the first strategy that selects tests inside this
// command from a previous trace. The command stays one record. A file
// selector is a different strategy and is not returned here.
func (f *Factory) TraceSelector(repoRoot string, cmd model.Command) strategy.TraceSelector {
	if f == nil {
		return nil
	}
	for _, s := range f.strategies {
		sel, ok := s.(strategy.TraceSelector)
		if !ok {
			continue
		}
		if sel.Owns(repoRoot, cmd) {
			return sel
		}
	}
	return nil
}

func (f *Factory) expandOne(ctx context.Context, repoRoot string, cmd model.Command) ([]model.Command, error) {
	for _, s := range f.strategies {
		if !s.Applies(cmd.Argv) {
			continue
		}
		parts, err := s.Expand(ctx, repoRoot, cmd)
		if err != nil {
			return nil, err
		}
		// An empty result would drop the command. Run the original instead.
		if len(parts) == 0 {
			return []model.Command{cmd}, nil
		}
		return parts, nil
	}
	return []model.Command{cmd}, nil
}
