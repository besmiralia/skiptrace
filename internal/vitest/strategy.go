package vitest

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/pmscript"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

// selector implements strategy.FileSelector. Expand does not split the
// command: one Vitest process runs every selected file.
var _ strategy.FileSelector = selector{}

// configNames is Vitest 3.2's search order. The first file that exists in a
// directory wins, and the search walks parents only after that directory.
var configNames = []string{
	"vitest.config.ts",
	"vitest.config.mts",
	"vitest.config.cts",
	"vitest.config.js",
	"vitest.config.mjs",
	"vitest.config.cjs",
	"vite.config.ts",
	"vite.config.mts",
	"vite.config.cts",
	"vite.config.js",
	"vite.config.mjs",
	"vite.config.cjs",
}

var ansiCSI = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// New is the Vitest selector. The factory in internal/expand is the caller.
func New() strategy.Strategy { return selector{} }

type selector struct{}

func (selector) ID() string { return "vitest" }

// Applies reports whether argv[0] is the vitest binary.
//
// A package-manager test script is not decided here. Applies does not receive
// the command working directory, and reading the process working directory
// would select the wrong package in a monorepo. Owns reads that package.
func (selector) Applies(argv []string) bool {
	return len(argv) > 0 && isVitestName(argv[0])
}

// Owns reports whether this command should be selected.
// The package.json is the one in the command's working directory.
func (selector) Owns(repoRoot string, cmd model.Command) bool {
	if len(cmd.Argv) > 0 && isVitestName(cmd.Argv[0]) {
		return true
	}
	words, ok := pmscript.TestWords(repoRoot, cmd)
	return ok && len(words) > 0 && isVitestName(words[0])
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
	bin, args, cwd, ok := commandLine(repoRoot, cmd)
	if !ok {
		return strategy.FileRun{}, false, nil
	}
	parsed := parseVitestArgs(args)
	if parsed.block || !parsed.run {
		return strategy.FileRun{}, false, nil
	}
	for _, file := range parsed.positionals {
		if strings.HasPrefix(file, "-") {
			return strategy.FileRun{}, false, nil
		}
	}
	userConfig, ok := userConfigPath(repoRoot, cwd, parsed)
	if !ok {
		return strategy.FileRun{}, false, nil
	}
	files, err := listTestFiles(ctx, bin, cwd, parsed, userConfig)
	if err != nil {
		if ctx.Err() != nil {
			return strategy.FileRun{}, false, ctx.Err()
		}
		return strategy.FileRun{}, false, nil
	}
	if err := ctx.Err(); err != nil {
		return strategy.FileRun{}, false, err
	}
	if len(files) < 2 {
		return strategy.FileRun{}, false, nil
	}

	tmp, err := os.MkdirTemp("", "skiptrace-vitest-")
	if err != nil {
		return strategy.FileRun{}, false, nil
	}
	reportPath := filepath.Join(tmp, "report.json")
	reporterPath := filepath.Join(tmp, "reporter.mjs")
	if err := writeReporter(reporterPath); err != nil {
		return strategy.FileRun{}, false, nil
	}
	// The wrapper's parent has to exist before Vitest starts. node_modules/.vite
	// is an output, so the wrapper is not an input of the test files.
	wrapperPath := filepath.Join(cwd, "node_modules", ".vite", "skiptrace-vitest-config.mjs")
	if err := os.MkdirAll(filepath.Dir(wrapperPath), 0o755); err != nil {
		return strategy.FileRun{}, false, nil
	}
	if err := writeWrapper(wrapperPath, userConfig); err != nil {
		return strategy.FileRun{}, false, nil
	}
	reps := parsed.reporters
	if reps == nil {
		reps = []string{}
	}
	repJSON, err := json.Marshal(reps)
	if err != nil {
		return strategy.FileRun{}, false, nil
	}
	flags := append([]string(nil), parsed.flags...)
	run := strategy.FileRun{
		Files:      files,
		ReportPath: reportPath,
		Env: []string{
			"SKIPTRACE_VITEST_REPORT=" + reportPath,
			"SKIPTRACE_VITEST_REPORTER=" + reporterPath,
			"SKIPTRACE_VITEST_ROOT=" + filepath.Clean(repoRoot),
			"SKIPTRACE_VITEST_CWD=" + cwd,
			"SKIPTRACE_VITEST_CLI_REPORTERS=" + string(repJSON),
		},
		Argv: func(subset []string) []string {
			argv := make([]string, 0, 4+len(flags)+len(subset))
			argv = append(argv, bin, "run")
			argv = append(argv, flags...)
			argv = append(argv, "--config", wrapperPath)
			argv = append(argv, subset...)
			return argv
		},
	}
	return run, true, nil
}

func (selector) Collect(reportPath string) (map[string]strategy.FileFacts, bool) {
	b, err := os.ReadFile(reportPath)
	if err != nil || len(bytes.TrimSpace(b)) == 0 {
		return nil, false
	}
	var raw map[string]struct {
		Paths       []string `json:"paths"`
		Passed      bool     `json:"passed"`
		StatusKnown bool     `json:"statusKnown"`
	}
	if json.Unmarshal(b, &raw) != nil || len(raw) == 0 {
		return nil, false
	}
	out := make(map[string]strategy.FileFacts, len(raw))
	for key, rep := range raw {
		key, ok := cleanRel(key)
		if !ok {
			return nil, false
		}
		paths := make([]string, 0, len(rep.Paths))
		seen := map[string]struct{}{}
		for _, p := range rep.Paths {
			p, ok = cleanRel(p)
			if !ok {
				return nil, false
			}
			if _, dup := seen[p]; dup {
				continue
			}
			seen[p] = struct{}{}
			paths = append(paths, p)
		}
		sort.Strings(paths)
		out[key] = strategy.FileFacts{
			Paths:       paths,
			Passed:      rep.Passed,
			StatusKnown: rep.StatusKnown,
		}
	}
	return out, true
}

// commandLine returns the vitest binary and the arguments after it.
// A direct vitest argv keeps that argv[0]. A package script uses
// node_modules/.bin/vitest, walking from the package directory up to the
// repository root because pnpm hoists the binary. A missing binary stays
// whole instead of running npm and hoping the script is vitest.
func commandLine(repoRoot string, cmd model.Command) (bin string, args []string, cwd string, ok bool) {
	if len(cmd.Argv) == 0 {
		return "", nil, "", false
	}
	cwd = commandDir(repoRoot, cmd.Cwd)
	if !insideRepo(repoRoot, cwd) {
		return "", nil, "", false
	}
	if isVitestName(cmd.Argv[0]) {
		return cmd.Argv[0], cmd.Argv[1:], cwd, true
	}
	words, ok := pmscript.TestWords(repoRoot, cmd)
	if !ok || len(words) == 0 || !isVitestName(words[0]) {
		return "", nil, "", false
	}
	bin, ok = pmscript.FindBin(repoRoot, cwd, "vitest")
	if !ok {
		return "", nil, "", false
	}
	return bin, words[1:], cwd, true
}

func commandDir(repoRoot, cwd string) string {
	if cwd == "" || cwd == "." {
		return filepath.Clean(repoRoot)
	}
	return filepath.Clean(filepath.Join(repoRoot, filepath.FromSlash(cwd)))
}

func isVitestName(path string) bool {
	base := path
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	base = strings.TrimSuffix(base, ".cmd")
	return base == "vitest"
}

func insideRepo(repoRoot, abs string) bool {
	rel, err := filepath.Rel(filepath.Clean(repoRoot), filepath.Clean(abs))
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// userConfigPath is the config Vitest would load, or empty when the project
// has none. ok is false when the file is outside the repository or when
// bundling it would change import.meta.url. The original command then loads
// the config itself.
func userConfigPath(repoRoot, cwd string, parsed vitestArgs) (string, bool) {
	var candidate string
	if parsed.hasConfig {
		candidate = parsed.config
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(cwd, filepath.FromSlash(candidate))
		}
	} else {
		start := cwd
		if parsed.root != "" {
			start = parsed.root
			if !filepath.IsAbs(start) {
				start = filepath.Join(cwd, filepath.FromSlash(start))
			}
		}
		start = filepath.Clean(start)
		if !insideRepo(repoRoot, start) {
			return "", false
		}
		candidate = findConfig(start, filepath.Clean(repoRoot))
		if candidate == "" {
			return "", true
		}
	}
	return loadableConfig(repoRoot, candidate)
}

func loadableConfig(repoRoot, path string) (string, bool) {
	path = filepath.Clean(path)
	if !insideRepo(repoRoot, path) {
		return "", false
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	// The wrapper's static import is bundled by Vite. import.meta.url would
	// point at the bundle instead of the user's file, so a config that
	// mentions it stays whole.
	if bytes.Contains(b, []byte("import.meta")) {
		return "", false
	}
	return path, true
}

func findConfig(start, stop string) string {
	dir := filepath.Clean(start)
	stop = filepath.Clean(stop)
	for {
		for _, name := range configNames {
			p := filepath.Join(dir, name)
			st, err := os.Stat(p)
			if err == nil && st.Mode().IsRegular() {
				return p
			}
		}
		if dir == stop {
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func listTestFiles(ctx context.Context, bin, cwd string, parsed vitestArgs, userConfig string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	argv := make([]string, 0, 4+len(parsed.flags)+len(parsed.positionals))
	argv = append(argv, bin, "list", "--filesOnly")
	argv = append(argv, parsed.flags...)
	if userConfig != "" {
		argv = append(argv, "--config", userConfig)
	}
	argv = append(argv, parsed.positionals...)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = cwd
	cmd.Env = os.Environ()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	files, ok := parseListOutput(cwd, parsed.root, stdout.String())
	if !ok {
		return nil, os.ErrInvalid
	}
	return files, nil
}

// parseListOutput converts `vitest list --filesOnly` into cwd-relative paths.
// A project prefix or a space stays whole: both look like Vitest's "[name] path"
// line, and guessing would attach the wrong file to the command.
func parseListOutput(cwd, rootOpt, stdout string) ([]string, bool) {
	base := cwd
	if rootOpt != "" {
		if filepath.IsAbs(rootOpt) {
			base = filepath.Clean(rootOpt)
		} else {
			base = filepath.Clean(filepath.Join(cwd, filepath.FromSlash(rootOpt)))
		}
	}
	seen := map[string]struct{}{}
	var files []string
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(ansiCSI.ReplaceAllString(line, ""))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") || strings.ContainsAny(line, " \t") {
			return nil, false
		}
		abs := line
		if !filepath.IsAbs(line) {
			abs = filepath.Join(base, filepath.FromSlash(line))
		}
		rel, err := filepath.Rel(cwd, filepath.Clean(abs))
		if err != nil {
			return nil, false
		}
		rel = filepath.ToSlash(rel)
		rel, ok := cleanRel(rel)
		if !ok {
			return nil, false
		}
		if strings.HasPrefix(rel, "-") {
			return nil, false
		}
		if _, dup := seen[rel]; dup {
			continue
		}
		seen[rel] = struct{}{}
		files = append(files, rel)
	}
	if len(files) == 0 {
		return nil, false
	}
	sort.Strings(files)
	return files, true
}

func cleanRel(p string) (string, bool) {
	if p == "" || p == "." || strings.HasPrefix(p, "/") || strings.Contains(p, `\`) {
		return "", false
	}
	p = strings.TrimPrefix(p, "./")
	if p == "" {
		return "", false
	}
	var parts []string
	for _, part := range strings.Split(p, "/") {
		switch part {
		case "", ".", "..":
			return "", false
		default:
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "/"), true
}
