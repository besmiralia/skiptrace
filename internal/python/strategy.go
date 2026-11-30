// Package python splits pytest and unittest commands into one command per test file.
//
// Discovery reads the tree and pytest config. It does not run python, pytest,
// or unittest. Fewer than two files, an unknown flag, or a config that cannot
// be parsed leaves the command whole so the tests still run.
package python

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/besmiralia/skiptrace/internal/cmdsplit"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

// errLeave tells Expand to return the original command unchanged.
var errLeave = errors.New("python: leave command whole")

// New is the Python strategy. The factory in internal/expand is the only caller.
func New() strategy.Strategy { return pythonStrategy{} }

type pythonStrategy struct{}

func (pythonStrategy) ID() string { return "python" }

// Applies reports whether argv is a pytest or unittest command.
// Unknown flags and shared-output flags are still Python: Expand leaves those
// commands whole. Applies does not look at the filesystem.
func (pythonStrategy) Applies(argv []string) bool {
	_, ok := parseInvocation(argv)
	return ok
}

func (pythonStrategy) Expand(ctx context.Context, repoRoot string, cmd model.Command) ([]model.Command, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	inv, ok := parseInvocation(cmd.Argv)
	if !ok {
		return []model.Command{cmd}, nil
	}
	cwd := filepath.Clean(filepath.Join(repoRoot, filepath.FromSlash(cmd.Cwd)))
	var (
		flags []string
		files []string
		err   error
	)
	switch inv.module {
	case "pytest":
		flags, files, err = expandPytest(ctx, repoRoot, cwd, inv)
	case "unittest":
		flags, files, err = expandUnittest(ctx, cwd, inv)
	default:
		return []model.Command{cmd}, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || len(files) < 2 {
		return []model.Command{cmd}, nil
	}
	out := make([]model.Command, 0, len(files))
	for _, rel := range files {
		if cmdsplit.Escapes(rel) {
			return []model.Command{cmd}, nil
		}
		argv := make([]string, 0, len(inv.prefix)+len(flags)+1)
		argv = append(argv, inv.prefix...)
		argv = append(argv, flags...)
		argv = append(argv, rel)
		out = append(out, model.Command{
			Name: cmdsplit.ChildName(cmd.Name, rel),
			Argv: argv,
			Cwd:  cmd.Cwd,
			Lang: append([]string(nil), cmd.Lang...),
		})
	}
	cmdsplit.Sort(out)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

type invocation struct {
	prefix []string
	module string // "pytest" or "unittest"
	args   []string
}

func parseInvocation(argv []string) (invocation, bool) {
	if len(argv) == 0 {
		return invocation{}, false
	}
	base := filepath.Base(argv[0])
	if base == "pytest" || base == "py.test" || base == "pytest3" {
		return invocation{
			prefix: []string{argv[0]},
			module: "pytest",
			args:   append([]string(nil), argv[1:]...),
		}, true
	}
	if !pythonLauncher(base) {
		return invocation{}, false
	}
	i := 1
	for i < len(argv) {
		a := argv[i]
		if a == "-m" {
			if i+1 >= len(argv) {
				return invocation{}, false
			}
			mod := argv[i+1]
			if mod != "pytest" && mod != "unittest" {
				return invocation{}, false
			}
			return invocation{
				prefix: append([]string(nil), argv[:i+2]...),
				module: mod,
				args:   append([]string(nil), argv[i+2:]...),
			}, true
		}
		n, ok := launcherWidth(a, argv[i+1:])
		if !ok {
			return invocation{}, false
		}
		i += n
	}
	return invocation{}, false
}

func pythonLauncher(base string) bool {
	switch base {
	case "python", "python3", "pypy", "pypy3":
		return true
	}
	for _, pre := range []string{"python2.", "python3."} {
		rest, ok := strings.CutPrefix(base, pre)
		if ok && allDigits(rest) {
			return true
		}
	}
	return false
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// launcherWidth is the number of argv tokens consumed by one Python flag
// that may appear before -m. -X and -W take a value. Any other token means
// this argv is not a pytest or unittest command.
func launcherWidth(flag string, rest []string) (int, bool) {
	switch flag {
	case "-B", "-E", "-I", "-s", "-S", "-u", "-O", "-OO", "-v", "-P":
		return 1, true
	case "-X", "-W":
		if len(rest) == 0 {
			return 0, false
		}
		return 2, true
	}
	if len(flag) > 2 && (strings.HasPrefix(flag, "-X") || strings.HasPrefix(flag, "-W")) {
		return 1, true
	}
	return 0, false
}

func slashRel(cwd, abs string) (string, error) {
	rel, err := filepath.Rel(cwd, abs)
	if err != nil {
		return "", err
	}
	if cmdsplit.Escapes(rel) {
		return "", errLeave
	}
	return filepath.ToSlash(rel), nil
}

func absPath(cwd, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(cwd, filepath.FromSlash(p)))
}

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func inside(root, dir string) bool {
	if dir == root {
		return true
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return !cmdsplit.Escapes(rel) && !filepath.IsAbs(rel)
}

// walkTree lists regular files under abs. descend reports whether a child
// directory is entered. keep reports whether a file is included. A missing
// start path yields no files.
func walkTree(ctx context.Context, cwd, abs string, descend func(name, rel string) bool, keep func(name, rel string) bool) ([]string, error) {
	info, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return nil, nil
		}
		rel, err := slashRel(cwd, abs)
		if err != nil {
			return nil, err
		}
		if keep != nil && !keep(filepath.Base(abs), rel) {
			return nil, nil
		}
		return []string{rel}, nil
	}
	var files []string
	seen := map[string]struct{}{}
	var walk func(string) error
	walk = func(dir string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		for _, e := range entries {
			name := e.Name()
			child := filepath.Join(dir, name)
			rel, err := slashRel(cwd, child)
			if err != nil {
				return err
			}
			if e.IsDir() {
				if descend != nil && !descend(name, rel) {
					continue
				}
				if err := walk(child); err != nil {
					return err
				}
				continue
			}
			if !e.Type().IsRegular() {
				continue
			}
			if keep != nil && !keep(name, rel) {
				continue
			}
			if _, ok := seen[rel]; ok {
				continue
			}
			seen[rel] = struct{}{}
			files = append(files, rel)
		}
		return nil
	}
	if err := walk(abs); err != nil {
		return nil, err
	}
	return files, nil
}
