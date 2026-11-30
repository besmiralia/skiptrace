// Package strategy is the contract a language implements to split test commands.
//
// The factory in internal/expand chooses one strategy per command. A new
// language does not edit the runner. It implements Strategy and is passed to
// the factory.
package strategy

import (
	"context"

	"github.com/besmiralia/skiptrace/internal/model"
)

// Strategy expands test commands for one language.
//
// Applies is the ownership check. It looks at argv only. It does not walk
// the filesystem and it does not start a process. The first strategy whose
// Applies is true owns the command, even when Expand then leaves it unchanged.
//
// Expand returns the original command when the selection is already one unit,
// fewer than two units exist, a flag is not understood, or discovery is
// incomplete. That is fail-open: the tests still run. Return a non-nil error
// only when ctx is done.
//
// Copy Lang. Do not set ForceRun. Name children with cmdsplit.ChildName and
// sort them with cmdsplit.Sort. Keep Cwd unchanged unless the unit has to run
// in another directory inside the repository.
type Strategy interface {
	// ID is the language name used when listing the factory ("go", "python").
	ID() string
	Applies(argv []string) bool
	Expand(ctx context.Context, repoRoot string, cmd model.Command) ([]model.Command, error)
}
