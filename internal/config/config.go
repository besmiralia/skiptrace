package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/besmiralia/skiptrace/internal/model"
)

type Config struct {
	Version    int         `json:"version"`
	Store      Store       `json:"store"`
	Tests      string      `json:"tests"` // path to explicit tests file (required)
	Observer   ObserverCfg `json:"observer"`
	Env        EnvCfg      `json:"env"`
	Flaky      FlakyCfg    `json:"flaky"`
	GC         GCCfg       `json:"gc"`
	Jobs       int         `json:"jobs"`
	Ignore     []string    `json:"ignore"`
	Outputs    []string    `json:"outputs"`
	Overhead   OverheadCfg `json:"overhead"`
	AlwaysRun  []string    `json:"always_run"`
	AlwaysSkip []string    `json:"always_skip"`
}

type OverheadCfg struct {
	MaxPrepare string  `json:"max_prepare"`
	MaxRatio   float64 `json:"max_ratio"`
	OnExceed   string  `json:"on_exceed"`
}

type Store struct {
	Path string `json:"path"`
}

type ObserverCfg struct {
	Kind       string `json:"kind"`
	HelperPath string `json:"helper_path"`
	StracePath string `json:"strace_path"`
}

type EnvCfg struct {
	Exclude []string `json:"exclude"`
	Redact  []string `json:"redact"`
}

type FlakyCfg struct {
	Window int `json:"window"`
}

type GCCfg struct {
	KeepPerCommand int    `json:"keep_per_command"`
	KeepInputSets  int    `json:"keep_input_sets"`
	MaxAge         string `json:"max_age"`
}

type TestsFile struct {
	Commands []model.Command `json:"commands"`
}

const (
	defaultTestsJSON = "tests.json"
	defaultTestsYAML = "tests.yaml"
)

func Default() *Config {
	return &Config{
		Version: 1,
		Tests:   defaultTestsJSON,
		Observer: ObserverCfg{
			Kind:       "auto",
			HelperPath: "/usr/libexec/skiptrace/skiptrace-observer",
			StracePath: "strace",
		},
		Env: EnvCfg{
			Redact: []string{"*TOKEN*", "*SECRET*", "*PASSWORD*", "*PASSWD*", "*_KEY", "*CREDENTIAL*"},
		},
		Flaky: FlakyCfg{Window: model.FlakyWindow},
		GC: GCCfg{
			KeepPerCommand: 8,
			KeepInputSets:  8,
			MaxAge:         "720h",
		},
		Jobs:    1,
		Ignore:  []string{".git/**", ".skiptrace/**"},
		Outputs: []string{"**/target/**", "**/build/**", "**/__pycache__/**"},
		Overhead: OverheadCfg{
			MaxPrepare: "5s",
			MaxRatio:   0.30,
			OnExceed:   "run-all",
		},
	}
}

func decodeJSON(b []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func Load(path string) (*Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	format, err := detectFormat(path, b)
	if err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	// A YAML file that omits tests names tests.yaml. A JSON file that omits
	// tests keeps the default tests.json, so existing configs stay valid.
	if format == formatYAML {
		cfg.Tests = defaultTestsYAML
	}
	if err := decodeInto(format, b, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if cfg.Version != 1 {
		return nil, fmt.Errorf("unsupported config version %d", cfg.Version)
	}
	if cfg.Tests == "" {
		return nil, fmt.Errorf("config must set tests: path to explicit tests file")
	}
	if cfg.Jobs < 1 {
		cfg.Jobs = 1
	}
	if cfg.Flaky.Window == 0 {
		cfg.Flaky.Window = model.FlakyWindow
	}
	return cfg, nil
}

// defaultTestsNames are the tests files used when no config file names one.
// tests.yaml is the file to write. tests.json remains valid.
func defaultTestsNames() []string {
	return []string{"tests.yaml", "tests.yml", "tests.json"}
}

// ResolveDefaultTestsFile picks the tests file when no config file is present.
// Exactly one of tests.yaml, tests.yml, and tests.json may exist.
func ResolveDefaultTestsFile(repoRoot string) (string, error) {
	var found []string
	for _, name := range defaultTestsNames() {
		if _, err := os.Stat(filepath.Join(repoRoot, name)); err == nil {
			found = append(found, name)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("tests file not found: add tests.yaml or tests.json")
	case 1:
		return found[0], nil
	default:
		return "", fmt.Errorf("multiple tests files found (set tests in the config): %s", strings.Join(found, ", "))
	}
}

// configFileNames is the in-repo search list (section 4.5).
// Any one of these is accepted. More than one is an error.
// skiptrace.yaml is the file to write by hand; the JSON names stay valid.
// action/config-files.sh repeats this list. load_test.go checks they match.
func configFileNames() []string {
	return []string{
		"skiptrace.yaml",
		"skiptrace.yml",
		"skiptrace.json",
		".skiptrace.yaml",
		".skiptrace.yml",
		".skiptrace.json",
		filepath.Join(".skiptrace", "config.yaml"),
		filepath.Join(".skiptrace", "config.yml"),
		filepath.Join(".skiptrace", "config.json"),
	}
}

// configSearchPaths is configFileNames joined to repoRoot.
func configSearchPaths(repoRoot string) []string {
	names := configFileNames()
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = filepath.Join(repoRoot, name)
	}
	return out
}

// FindConfig returns at most one config path under repoRoot or an error if multiple exist.
func FindConfig(repoRoot string) (string, error) {
	var found []string
	for _, p := range configSearchPaths(repoRoot) {
		if _, err := os.Stat(p); err == nil {
			found = append(found, p)
		}
	}
	if len(found) > 1 {
		return "", fmt.Errorf("multiple config files found (use --config): %s", strings.Join(found, ", "))
	}
	if len(found) == 1 {
		return found[0], nil
	}
	return "", nil
}

// ResolveConfigPath applies section 4.5 search order.
func ResolveConfigPath(repoRoot, flagPath string) (string, error) {
	if flagPath != "" {
		return flagPath, nil
	}
	if env := os.Getenv("SKIPTRACE_CONFIG"); env != "" {
		return env, nil
	}
	return FindConfig(repoRoot)
}

func LoadTests(testsPath, repoRoot string) ([]model.Command, error) {
	if !filepath.IsAbs(testsPath) {
		testsPath = filepath.Join(repoRoot, testsPath)
	}
	b, err := os.ReadFile(testsPath)
	if err != nil {
		return nil, fmt.Errorf("read tests file %s: %w", testsPath, err)
	}
	format, err := detectFormat(testsPath, b)
	if err != nil {
		return nil, fmt.Errorf("parse tests file: %w", err)
	}
	var tf TestsFile
	if err := decodeInto(format, b, &tf); err != nil {
		return nil, fmt.Errorf("parse tests file: %w", err)
	}
	if len(tf.Commands) == 0 {
		return nil, fmt.Errorf("tests file must list at least one command")
	}
	for i := range tf.Commands {
		if tf.Commands[i].Cwd == "" {
			tf.Commands[i].Cwd = "."
		}
		if tf.Commands[i].Name == "" {
			return nil, fmt.Errorf("command %d missing name", i)
		}
		if len(tf.Commands[i].Argv) == 0 {
			return nil, fmt.Errorf("command %q missing argv", tf.Commands[i].Name)
		}
	}
	return tf.Commands, nil
}

func ResolveStorePath(cfg *Config, repoRoot string) string {
	if cfg.Store.Path != "" {
		if filepath.IsAbs(cfg.Store.Path) {
			return cfg.Store.Path
		}
		return filepath.Join(repoRoot, cfg.Store.Path)
	}
	return filepath.Join(repoRoot, ".skiptrace", "store")
}

func RepoRoot(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		}
		for _, p := range configSearchPaths(dir) {
			if _, err := os.Stat(p); err == nil {
				return dir, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Abs(start)
		}
		dir = parent
	}
}

// BuiltinOutputs are tool caches skiptrace always treats as outputs, even when
// a config replaces the default outputs list. Vite and Vitest create .vite and
// .vite-temp while a test command is running; those names must not change the
// parent directory listing.
var BuiltinOutputs = []string{
	"**/.vite/**",
	"**/.vite-temp/**",
}

// EffectiveOutputs is the user list plus BuiltinOutputs.
func EffectiveOutputs(user []string) []string {
	out := make([]string, 0, len(BuiltinOutputs)+len(user))
	out = append(out, BuiltinOutputs...)
	out = append(out, user...)
	return out
}

// SkipPath reports whether abs, relative to repoRoot, matches an ignore or output glob.
func SkipPath(repoRoot, abs string, ignore, outputs []string) bool {
	rel, err := filepath.Rel(repoRoot, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	rel = filepath.ToSlash(rel)
	for _, g := range ignore {
		if MatchGlob(g, rel) {
			return true
		}
	}
	for _, g := range EffectiveOutputs(outputs) {
		if MatchGlob(g, rel) {
			return true
		}
	}
	return false
}

// MatchGlob matches path globs. ** is a whole path segment and matches any
// number of segments, including none. A pattern ending in /** also matches
// the directory itself. * does not cross /.
func MatchGlob(pattern, path string) bool {
	pattern = strings.TrimPrefix(pattern, "./")
	path = strings.TrimPrefix(path, "./")
	if strings.HasSuffix(pattern, "/**") {
		base := strings.TrimSuffix(pattern, "/**")
		if path == base {
			return true
		}
	}
	return matchSegments(splitGlob(pattern), splitGlob(path))
}

func splitGlob(p string) []string {
	if p == "" || p == "." {
		return nil
	}
	return strings.Split(p, "/")
}

func matchSegments(pat, path []string) bool {
	for {
		if len(pat) == 0 {
			return len(path) == 0
		}
		if pat[0] == "**" {
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(path); i++ {
				if matchSegments(pat[1:], path[i:]) {
					return true
				}
			}
			return false
		}
		if len(path) == 0 {
			return false
		}
		ok, err := filepath.Match(pat[0], path[0])
		if err != nil || !ok {
			return false
		}
		pat = pat[1:]
		path = path[1:]
	}
}
