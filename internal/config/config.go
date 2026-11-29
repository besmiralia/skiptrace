package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/besmiralia/skiptrace/internal/model"
)

type Config struct {
	Version int    `yaml:"version"`
	Store   Store  `yaml:"store"`
	Tests   string `yaml:"tests"` // path to explicit tests file (required)
	Observer ObserverCfg `yaml:"observer"`
	Env     EnvCfg `yaml:"env"`
	Flaky   FlakyCfg `yaml:"flaky"`
	GC      GCCfg `yaml:"gc"`
	Jobs    int    `yaml:"jobs"`
	Ignore  []string `yaml:"ignore"`
	Outputs  []string    `yaml:"outputs"`
	Overhead OverheadCfg `yaml:"overhead"`
}

type OverheadCfg struct {
	MaxPrepare string  `yaml:"max_prepare"`
	MaxRatio   float64 `yaml:"max_ratio"`
	OnExceed   string  `yaml:"on_exceed"`
}

type Store struct {
	Path string `yaml:"path"`
}

type ObserverCfg struct {
	Kind       string `yaml:"kind"` // auto, fanotify-helper, strace, fake
	HelperPath string `yaml:"helper_path"`
	StracePath string `yaml:"strace_path"`
}

type EnvCfg struct {
	Exclude []string `yaml:"exclude"`
	Redact  []string `yaml:"redact"`
}

type FlakyCfg struct {
	Window int `yaml:"window"`
}

type GCCfg struct {
	KeepPerCommand int    `yaml:"keep_per_command"`
	KeepInputSets  int    `yaml:"keep_input_sets"`
	MaxAge         string `yaml:"max_age"`
}

type TestsFile struct {
	Commands []model.Command `yaml:"commands"`
}

func Default() *Config {
	return &Config{
		Version: 1,
		Tests:   "tests.yaml",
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
		Jobs: 1,
		Ignore: []string{".git/**", ".skiptrace/**"},
		Outputs: []string{"**/target/**", "**/build/**", "**/__pycache__/**"},
		Overhead: OverheadCfg{
			MaxPrepare: "5s",
			MaxRatio:   0.10,
			OnExceed:   "run-all",
		},
	}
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
	if err := yaml.Unmarshal(b, cfg); err != nil {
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

func FindConfig(repoRoot string) (string, error) {
	for _, name := range []string{"skiptrace.yaml", ".skiptrace.yaml"} {
		p := filepath.Join(repoRoot, name)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", nil
}

func LoadTests(testsPath, repoRoot string) ([]model.Command, error) {
	if !filepath.IsAbs(testsPath) {
		testsPath = filepath.Join(repoRoot, testsPath)
	}
	b, err := os.ReadFile(testsPath)
	if err != nil {
		return nil, fmt.Errorf("read tests file %s: %w", testsPath, err)
	}
	var tf TestsFile
	if err := yaml.Unmarshal(b, &tf); err != nil {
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
		if _, err := os.Stat(filepath.Join(dir, "skiptrace.yaml")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Abs(start)
		}
		dir = parent
	}
}

func MatchGlob(pattern, path string) bool {
	pattern = strings.ReplaceAll(pattern, "**", "§§")
	pattern = strings.ReplaceAll(pattern, "*", "X")
	pattern = strings.ReplaceAll(pattern, "§§", "**")
	ok, _ := filepath.Match(pattern, path)
	if ok {
		return true
	}
	// simple ** support
	if strings.Contains(pattern, "**") {
		prefix := strings.TrimSuffix(pattern, "/**")
		return strings.HasPrefix(path, strings.TrimPrefix(prefix, "./"))
	}
	return false
}