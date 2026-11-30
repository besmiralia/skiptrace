package golang

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/besmiralia/skiptrace/internal/model"
)

type listedPackage struct {
	ImportPath   string
	Dir          string
	TestGoFiles  []string
	XTestGoFiles []string
}

// Expand splits a go test command into one command per package that has tests.
// A single package path is returned unchanged. go list runs in the command's
// working directory. If it fails, the command stays whole so the tests still run.
func Expand(ctx context.Context, repoRoot string, cmd model.Command) ([]model.Command, error) {
	parsed, ok := ParseTest(cmd.Argv)
	if !ok || parsed.Block || !multiPackage(parsed.Patterns) {
		return []model.Command{cmd}, nil
	}
	cwd := filepath.Join(repoRoot, filepath.FromSlash(cmd.Cwd))
	pkgs, rewriteSingle, err := listTestPackages(ctx, cwd, parsed)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return []model.Command{cmd}, nil
	}
	// One package inside a module is already what the user's command runs.
	// A workspace root is different: `go test ./...` there does not match the
	// modules in go.work, so even a single discovered package is rewritten.
	if len(pkgs) == 0 || (len(pkgs) < 2 && !rewriteSingle) {
		return []model.Command{cmd}, nil
	}
	out := make([]model.Command, 0, len(pkgs))
	for _, pkg := range pkgs {
		rel, err := filepath.Rel(cwd, pkg.Dir)
		if err != nil || escapes(rel) {
			return []model.Command{cmd}, nil
		}
		rel = filepath.ToSlash(rel)
		out = append(out, model.Command{
			Name: childName(cmd.Name, rel),
			Argv: rebuild(parsed, packageArg(rel)),
			Cwd:  cmd.Cwd,
			Lang: append([]string(nil), cmd.Lang...),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return strings.Join(out[i].Argv, "\x00") < strings.Join(out[j].Argv, "\x00")
	})
	return out, nil
}

type listedModule struct {
	Path string
	Dir  string
	Main bool
}

// listTestPackages returns packages that have tests. rewriteSingle is true when
// the packages were discovered from a go.work root, where the original pattern
// does not run those packages.
func listTestPackages(ctx context.Context, cwd string, parsed TestCmd) ([]listedPackage, bool, error) {
	if workspaceWide(cwd, parsed.Patterns) {
		pkgs, err := listWorkspacePackages(ctx, cwd, parsed)
		return pkgs, true, err
	}
	patterns := parsed.Patterns
	if len(patterns) == 0 {
		patterns = []string{"."}
	}
	pkgs, err := listPatternPackages(ctx, cwd, parsed, patterns)
	return pkgs, false, err
}

// workspaceWide is a go.work directory that is not itself a module. `go test ./...`
// from there reports that the directory contains no modules.
func workspaceWide(cwd string, patterns []string) bool {
	if len(patterns) != 1 || (patterns[0] != "./..." && patterns[0] != "...") {
		return false
	}
	if _, err := os.Stat(filepath.Join(cwd, "go.work")); err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(cwd, "go.mod")); err == nil {
		return false
	}
	return true
}

func listWorkspacePackages(ctx context.Context, cwd string, parsed TestCmd) ([]listedPackage, error) {
	mods, err := listModules(ctx, cwd, parsed)
	if err != nil {
		return nil, err
	}
	var pkgs []listedPackage
	for _, mod := range mods {
		if !mod.Main || mod.Dir == "" {
			continue
		}
		rel, err := filepath.Rel(cwd, mod.Dir)
		if err != nil || escapes(rel) || rel == "." {
			continue
		}
		pattern := "./" + filepath.ToSlash(rel) + "/..."
		found, err := listPatternPackages(ctx, cwd, parsed, []string{pattern})
		if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, found...)
	}
	return pkgs, nil
}

func listModules(ctx context.Context, cwd string, parsed TestCmd) ([]listedModule, error) {
	argv := []string{parsed.GoBin}
	argv = append(argv, parsed.Leading...)
	argv = append(argv, "list", "-m", "-json")
	out, err := runGo(ctx, cwd, argv)
	if err != nil {
		return nil, err
	}
	return decodeJSON[listedModule](out)
}

func listPatternPackages(ctx context.Context, cwd string, parsed TestCmd, patterns []string) ([]listedPackage, error) {
	argv := []string{parsed.GoBin}
	argv = append(argv, parsed.Leading...)
	argv = append(argv, "list", "-json")
	argv = append(argv, parsed.BuildFlags...)
	argv = append(argv, patterns...)
	out, err := runGo(ctx, cwd, argv)
	if err != nil {
		return nil, err
	}
	listed, err := decodeJSON[listedPackage](out)
	if err != nil {
		return nil, err
	}
	var pkgs []listedPackage
	for _, pkg := range listed {
		if len(pkg.TestGoFiles)+len(pkg.XTestGoFiles) == 0 || pkg.Dir == "" {
			continue
		}
		pkgs = append(pkgs, pkg)
	}
	return pkgs, nil
}

func runGo(ctx context.Context, cwd string, argv []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = cwd
	cmd.Env = os.Environ()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return stdout.Bytes(), nil
}

func decodeJSON[T any](b []byte) ([]T, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	var out []T
	for {
		var item T
		if err := dec.Decode(&item); err != nil {
			if err == io.EOF {
				return out, nil
			}
			return nil, err
		}
		out = append(out, item)
	}
}

func rebuild(p TestCmd, pattern string) []string {
	argv := []string{p.GoBin}
	argv = append(argv, p.Leading...)
	argv = append(argv, "test")
	argv = append(argv, p.Flags...)
	if !p.HasCount {
		argv = append(argv, "-count=1")
	}
	argv = append(argv, pattern)
	if p.SawArgs {
		argv = append(argv, "-args")
		argv = append(argv, p.BinaryArgs...)
	}
	return argv
}

func packageArg(rel string) string {
	if rel == "." || rel == "" {
		return "."
	}
	return "./" + strings.TrimPrefix(rel, "./")
}

func childName(parent, rel string) string {
	rel = strings.TrimPrefix(rel, "./")
	if rel == "." || rel == "" {
		return parent
	}
	if parent == rel || strings.HasSuffix(parent, "/"+rel) {
		return parent
	}
	if parent == "" {
		return rel
	}
	return parent + "/" + rel
}

func escapes(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}
