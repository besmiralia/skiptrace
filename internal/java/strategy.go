// Package java splits Maven and Gradle test commands into one command per
// module or project.
//
// This strategy does not split a single module into test classes. Maven and
// Gradle compile every source in the module, so per-class commands would not
// skip. The unit is a Maven module or a Gradle project.
package java

import (
	"context"
	"errors"
	"path"
	"path/filepath"
	"strings"

	"github.com/besmiralia/skiptrace/internal/cmdsplit"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

// errKeepWhole means the command stays as the user wrote it. Discovery
// failures are fail-open: the tests still run.
var errKeepWhole = errors.New("keep command whole")

// New is the Java strategy. The factory in internal/expand is the only caller.
func New() strategy.Strategy { return javaStrategy{} }

type javaStrategy struct{}

func (javaStrategy) ID() string { return "java" }

// Applies reports whether argv is a Maven or Gradle test command.
// It looks at argv only. A flag that later blocks a split still matches, so
// this strategy owns the command and Expand leaves it unchanged.
func (javaStrategy) Applies(argv []string) bool {
	if cmd, ok := parseMaven(argv); ok && cmd.runsTests {
		return true
	}
	if cmd, ok := parseGradle(argv); ok && cmd.runsTests {
		return true
	}
	return false
}

func (javaStrategy) Expand(ctx context.Context, repoRoot string, cmd model.Command) ([]model.Command, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if parsed, ok := parseMaven(cmd.Argv); ok && parsed.runsTests {
		return expandMaven(ctx, repoRoot, cmd, parsed)
	}
	if parsed, ok := parseGradle(cmd.Argv); ok && parsed.runsTests {
		return expandGradle(ctx, repoRoot, cmd, parsed)
	}
	return []model.Command{cmd}, nil
}

func copyLang(lang []string) []string {
	return append([]string(nil), lang...)
}

func resolveAgainst(base, p string) string {
	if p == "" {
		return base
	}
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(base, filepath.FromSlash(p))
}

// leavesWorkDir reports whether rel escapes the command working directory.
// The path is cleaned first so a ".." segment in the middle is visible to
// cmdsplit.Escapes.
func leavesWorkDir(rel string) bool {
	if rel == "" {
		return false
	}
	slash := strings.ReplaceAll(rel, "\\", "/")
	if strings.HasPrefix(slash, "/") || filepath.IsAbs(rel) {
		return true
	}
	slash = path.Clean(slash)
	return slash == ".." || strings.HasPrefix(slash, "../") || cmdsplit.Escapes(slash)
}

func relToCwd(cwd, dir string) (string, bool) {
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		return "", false
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(absCwd, absDir)
	if err != nil {
		return "", false
	}
	slash := filepath.ToSlash(rel)
	if leavesWorkDir(slash) {
		return "", false
	}
	return path.Clean(slash), true
}

func keepWhole(ctx context.Context, cmd model.Command, err error) ([]model.Command, error) {
	if err == nil {
		return []model.Command{cmd}, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return []model.Command{cmd}, nil
}
