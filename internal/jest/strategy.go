// Package jest selects test files inside one Jest process.
//
// The engine owns the store and the skip decision. This package recognizes
// jest commands, lists the test files, and reads the per-file report the
// setup hook writes. Expand never splits the command into one process per
// file: a shared edit would pay runner startup once per file.
package jest

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/pmscript"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

// New is the Jest selector. The factory in internal/expand is the caller.
func New() strategy.Strategy { return selector{} }

// selector implements strategy.FileSelector. The factory type-asserts it.
type selector struct{}

var _ strategy.FileSelector = selector{}

func (selector) ID() string { return "jest" }

// Applies reports whether argv[0] is the jest binary. It does not start a
// process. A package-manager test script is decided by Owns, which reads the
// package.json in the command's working directory. Flags such as --coverage
// still apply; Select leaves those commands whole.
func (selector) Applies(argv []string) bool {
	return len(argv) > 0 && isJestBin(argv[0])
}

// Owns reports whether this command should be selected.
func (selector) Owns(repoRoot string, cmd model.Command) bool {
	if len(cmd.Argv) > 0 && isJestBin(cmd.Argv[0]) {
		return true
	}
	words, ok := pmscript.TestWords(repoRoot, cmd)
	return ok && len(words) > 0 && isJestBin(words[0])
}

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
	words := jestWords(repoRoot, cmd)
	if len(words) == 0 {
		return strategy.FileRun{}, false, nil
	}
	parsed, ok := parseJestArgs(words[1:])
	if !ok || parsed.block {
		return strategy.FileRun{}, false, nil
	}
	dir := commandDir(repoRoot, cmd.Cwd)
	bin, ok := jestExecutable(dir, cmd)
	if !ok {
		return strategy.FileRun{}, false, nil
	}
	files, err := listTests(ctx, bin, dir, words[1:])
	if err != nil {
		if ctx.Err() != nil {
			return strategy.FileRun{}, false, ctx.Err()
		}
		return strategy.FileRun{}, false, nil
	}
	if len(files) < 2 {
		return strategy.FileRun{}, false, nil
	}
	cfg, ok, err := loadConfig(ctx, bin, dir, words[1:])
	if err != nil {
		if ctx.Err() != nil {
			return strategy.FileRun{}, false, ctx.Err()
		}
		return strategy.FileRun{}, false, nil
	}
	if !ok {
		return strategy.FileRun{}, false, nil
	}
	reportDir, configPath, err := writeRunFiles(cfg, repoRoot)
	if err != nil || ctx.Err() != nil {
		if ctx.Err() != nil {
			return strategy.FileRun{}, false, ctx.Err()
		}
		return strategy.FileRun{}, false, nil
	}
	// Workers stay parallel. Each process writes w-<pid>.json and Collect
	// unions them. --runInBand is copied when the user asked for it and is
	// not added otherwise.
	injectJSON := !parsed.sawJSON && !parsed.sawOutput
	flags := append([]string(nil), parsed.copy...)
	jsonFlags := append([]string(nil), parsed.jsonFlags...)
	return strategy.FileRun{
		Files:      files,
		ReportPath: reportDir,
		Argv: func(subset []string) []string {
			args := []string{bin, "--config", configPath, "--runTestsByPath"}
			args = append(args, flags...)
			if injectJSON {
				args = append(args, "--json", "--outputFile", filepath.Join(reportDir, "jest-results.json"))
			} else {
				args = append(args, jsonFlags...)
			}
			for _, file := range subset {
				if strings.HasPrefix(file, "-") {
					args = append(args, "--")
					break
				}
			}
			return append(args, subset...)
		},
	}, true, nil
}

func jestWords(repoRoot string, cmd model.Command) []string {
	if len(cmd.Argv) == 0 {
		return nil
	}
	if isJestBin(cmd.Argv[0]) {
		return cmd.Argv
	}
	words, ok := pmscript.TestWords(repoRoot, cmd)
	if !ok || len(words) == 0 || !isJestBin(words[0]) {
		return nil
	}
	return words
}

func isJestBin(path string) bool {
	base := baseName(path)
	if len(base) > 4 && strings.EqualFold(base[len(base)-4:], ".cmd") {
		base = base[:len(base)-4]
	}
	return base == "jest"
}

func baseName(path string) string {
	i := strings.LastIndexAny(path, `/\`)
	if i >= 0 {
		return path[i+1:]
	}
	return path
}

func commandDir(repoRoot, cwd string) string {
	if cwd == "" || cwd == "." {
		return repoRoot
	}
	return filepath.Join(repoRoot, filepath.FromSlash(cwd))
}

// jestExecutable is argv[0] when the command is already jest. An npm test
// script whose words are `jest` runs node_modules/.bin/jest instead of npm,
// so the engine can keep the original argv as the record key.
func jestExecutable(dir string, cmd model.Command) (string, bool) {
	if len(cmd.Argv) > 0 && isJestBin(cmd.Argv[0]) {
		return executable(dir, cmd.Argv[0]), true
	}
	bin := filepath.Join(dir, "node_modules", ".bin", "jest")
	st, err := os.Stat(bin)
	if err != nil || st.IsDir() {
		return "", false
	}
	return bin, true
}

func executable(dir, bin string) string {
	if strings.ContainsAny(bin, `/\`) && !filepath.IsAbs(bin) {
		return filepath.Join(dir, bin)
	}
	return bin
}

func listTests(ctx context.Context, bin, dir string, userArgs []string) ([]string, error) {
	out, err := commandOutput(ctx, bin, dir, argsWith(userArgs, "--listTests"))
	if err != nil {
		return nil, err
	}
	return parseListTests(dir, out)
}

func parseListTests(dir string, out []byte) ([]string, error) {
	dir = filepath.Clean(dir)
	seen := map[string]struct{}{}
	var files []string
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		s := strings.TrimSpace(string(line))
		if s == "" {
			continue
		}
		if !filepath.IsAbs(s) {
			return nil, errNotList
		}
		rel, err := filepath.Rel(dir, filepath.Clean(s))
		if err != nil {
			return nil, errNotList
		}
		rel = filepath.ToSlash(rel)
		if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
			return nil, errNotList
		}
		if _, ok := seen[rel]; ok {
			continue
		}
		seen[rel] = struct{}{}
		files = append(files, rel)
	}
	sort.Strings(files)
	return files, nil
}

// errNotList means --listTests did not print a path list. Callers treat it
// as "stay whole", not as a canceled context.
var errNotList = errString("jest --listTests output is not a path list")

type errString string

func (e errString) Error() string { return string(e) }

func loadConfig(ctx context.Context, bin, dir string, userArgs []string) (map[string]any, bool, error) {
	out, err := commandOutput(ctx, bin, dir, argsWith(userArgs, "--showConfig"))
	if err != nil {
		return nil, false, err
	}
	body := extractJSON(out)
	if body == nil {
		return nil, false, nil
	}
	var parsed struct {
		Configs []map[string]any `json:"configs"`
		Global  map[string]any   `json:"globalConfig"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return nil, false, nil
	}
	cfg, ok := prepareConfig(parsed.Configs, parsed.Global)
	return cfg, ok, nil
}

func extractJSON(b []byte) []byte {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil
	}
	if b[0] == '{' {
		return b
	}
	i := bytes.IndexByte(b, '{')
	j := bytes.LastIndexByte(b, '}')
	if i >= 0 && j > i {
		return b[i : j+1]
	}
	return nil
}

func argsWith(args []string, flag string) []string {
	out := make([]string, 0, len(args)+1)
	for i, a := range args {
		if a == "--" {
			out = append(out, flag)
			out = append(out, args[i:]...)
			return out
		}
	}
	out = append(out, args...)
	return append(out, flag)
}

func writeRunFiles(cfg map[string]any, repoRoot string) (reportDir, configPath string, err error) {
	reportDir, err = os.MkdirTemp("", "skiptrace-jest-report-")
	if err != nil {
		return "", "", err
	}
	cfgDir, err := os.MkdirTemp("", "skiptrace-jest-cfg-")
	if err != nil {
		return "", "", err
	}
	hookPath := filepath.Join(cfgDir, "skiptrace-jest-hook.js")
	if err := os.WriteFile(hookPath, []byte(hookSource(reportDir, repoRoot)), 0o644); err != nil {
		return "", "", err
	}
	// Append. Replacing setupFilesAfterEnv would drop the user's setup.
	files, ok := appendSetup(cfg["setupFilesAfterEnv"], hookPath)
	if !ok {
		return "", "", errNotList
	}
	cfg["setupFilesAfterEnv"] = files
	buf, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", "", err
	}
	configPath = filepath.Join(cfgDir, "jest.config.json")
	if err := os.WriteFile(configPath, append(buf, '\n'), 0o644); err != nil {
		return "", "", err
	}
	return reportDir, configPath, nil
}

func appendSetup(existing any, hookPath string) ([]any, bool) {
	switch v := existing.(type) {
	case nil:
		return []any{hookPath}, true
	case []any:
		out := make([]any, 0, len(v)+1)
		out = append(out, v...)
		return append(out, hookPath), true
	default:
		return nil, false
	}
}

func commandOutput(ctx context.Context, bin, dir string, args []string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &bytes.Buffer{}
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	return stdout.Bytes(), nil
}
