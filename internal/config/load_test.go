package config

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadYAMLAndJSON(t *testing.T) {
	yamlCfg := `
# written by hand
version: 1
tests: suite.yaml
store:
  path: .skiptrace/store
observer:
  kind: auto
  helper_path: /usr/libexec/skiptrace/skiptrace-observer
  strace_path: strace
env:
  exclude: [CI]
  redact: ["*TOKEN*"]
flaky:
  window: 4
gc:
  keep_per_command: 3
  keep_input_sets: 2
  max_age: 24h
jobs: 2
ignore:
  - ".git/**"
  - ".skiptrace/**"
outputs:
  - "**/target/**"
overhead:
  max_prepare: 30s
  max_ratio: 0.30
  on_exceed: run-all
always_run: ["e2e/**"]
always_skip:
  - slow/**
`
	jsonCfg := `{
  "version": 1,
  "tests": "suite.yaml",
  "store": {"path": ".skiptrace/store"},
  "observer": {
    "kind": "auto",
    "helper_path": "/usr/libexec/skiptrace/skiptrace-observer",
    "strace_path": "strace"
  },
  "env": {"exclude": ["CI"], "redact": ["*TOKEN*"]},
  "flaky": {"window": 4},
  "gc": {"keep_per_command": 3, "keep_input_sets": 2, "max_age": "24h"},
  "jobs": 2,
  "ignore": [".git/**", ".skiptrace/**"],
  "outputs": ["**/target/**"],
  "overhead": {"max_prepare": "30s", "max_ratio": 0.30, "on_exceed": "run-all"},
  "always_run": ["e2e/**"],
  "always_skip": ["slow/**"]
}`
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "skiptrace.yaml")
	jsonPath := filepath.Join(dir, "skiptrace.json")
	if err := os.WriteFile(yamlPath, []byte(yamlCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jsonPath, []byte(jsonCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	fromYAML, err := Load(yamlPath)
	if err != nil {
		t.Fatal(err)
	}
	fromJSON, err := Load(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fromYAML, fromJSON) {
		t.Fatalf("yaml %#v\njson %#v", fromYAML, fromJSON)
	}
	if fromYAML.Jobs != 2 || fromYAML.Overhead.MaxPrepare != "30s" || fromYAML.Overhead.MaxRatio != 0.30 {
		t.Fatalf("fields %+v", fromYAML.Overhead)
	}
	if fromYAML.Tests != "suite.yaml" || len(fromYAML.Ignore) != 2 || fromYAML.AlwaysSkip[0] != "slow/**" {
		t.Fatalf("config %+v", fromYAML)
	}
}

func TestLoadTestsYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tests.yaml")
	body := `
# one command per package
commands:
  - name: go/orders
    argv: [go, test, "-count=1", ./orders]
    cwd: .
    lang: [go]
  - name: py
    argv:
      - python3
      - -m
      - pytest
    cwd: tests
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cmds, err := LoadTests(path, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cmds) != 2 {
		t.Fatalf("commands %#v", cmds)
	}
	if cmds[0].Name != "go/orders" || strings.Join(cmds[0].Argv, " ") != "go test -count=1 ./orders" || cmds[0].Lang[0] != "go" {
		t.Fatalf("first %#v", cmds[0])
	}
	if cmds[1].Cwd != "tests" || cmds[1].Argv[1] != "-m" {
		t.Fatalf("second %#v", cmds[1])
	}
}

func TestYAMLDefaultsAndRejection(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "skiptrace.yml")
	if err := os.WriteFile(yamlPath, []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(yamlPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tests != defaultTestsYAML {
		t.Fatalf("tests %q", cfg.Tests)
	}

	jsonPath := filepath.Join(dir, "other.json")
	if err := os.WriteFile(jsonPath, []byte(`{"version":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tests != defaultTestsJSON {
		t.Fatalf("json tests %q", cfg.Tests)
	}

	cases := []struct {
		name string
		body string
		want string
	}{
		{"unknown", "version: 1\nfoo: 1\n", "unknown field"},
		{"duplicate", "version: 1\nversion: 2\n", "duplicate field"},
		{"alias", "a: &a 1\nb: *a\n", "aliases"},
		{"glob", "outputs:\n  - **/target/**\n", "quote a value that starts with"},
		{"merge", "b:\n  <<: {x: 1}\n", "merge"},
		{"block", "tests: |\n  tests.yaml\n", "block scalars"},
		{"multi", "version: 1\n---\nversion: 1\n", "multiple YAML"},
		{"empty", "# comment only\n", "empty"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".yaml")
			if err := os.WriteFile(path, []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}

	testsPath := filepath.Join(dir, "bad-tests.yaml")
	if err := os.WriteFile(testsPath, []byte("commands:\n  - name: t\n    argv: [true]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = LoadTests(testsPath, dir)
	if err == nil || !strings.Contains(err.Error(), "quote true and false") {
		t.Fatalf("argv true: %v", err)
	}
}

func TestResolveDefaultTestsFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := ResolveDefaultTestsFile(dir); err == nil || !strings.Contains(err.Error(), "tests.yaml or tests.json") {
		t.Fatalf("missing: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tests.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveDefaultTestsFile(dir)
	if err != nil || got != "tests.json" {
		t.Fatalf("json %s %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tests.yaml"), []byte("commands: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveDefaultTestsFile(dir); err == nil || !strings.Contains(err.Error(), "multiple tests files") {
		t.Fatalf("both: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "tests.json")); err != nil {
		t.Fatal(err)
	}
	got, err = ResolveDefaultTestsFile(dir)
	if err != nil || got != "tests.yaml" {
		t.Fatalf("yaml %s %v", got, err)
	}
}

func TestFindConfigYAML(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "skiptrace.yaml")
	if err := os.WriteFile(yamlPath, []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := FindConfig(dir)
	if err != nil || got != yamlPath {
		t.Fatalf("got %s %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skiptrace.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = FindConfig(dir)
	if err == nil || !strings.Contains(err.Error(), "multiple config files") {
		t.Fatalf("multiple: %v", err)
	}

	parent := t.TempDir()
	child := filepath.Join(parent, "a", "b")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "skiptrace.yaml"), []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := RepoRoot(child)
	if err != nil || root != parent {
		t.Fatalf("root %s %v", root, err)
	}
}

func TestConfigNamesMatchAction(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "action", "config-files.sh"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	on := false
	for _, line := range strings.Split(string(b), "\n") {
		trim := strings.TrimSpace(line)
		if trim == "config_file_names=(" {
			on = true
			continue
		}
		if on && trim == ")" {
			break
		}
		if on && trim != "" && !strings.HasPrefix(trim, "#") {
			names = append(names, trim)
		}
	}
	got := configFileNames()
	if len(got) != len(names) {
		t.Fatalf("go %v\nsh %v", got, names)
	}
	for i, name := range got {
		if filepath.ToSlash(name) != names[i] {
			t.Fatalf("index %d go %s sh %s", i, name, names[i])
		}
	}
}

func TestActionYAMLMatchesCLI(t *testing.T) {
	script := filepath.Join("..", "..", "action", "yaml_to_json.py")
	cases := []string{
		"version: 1\ntests: tests.yaml\nstore:\n  path: .skiptrace/store\n",
		"version: 1\noverhead:\n  max_prepare: 120s\n  max_ratio: 0.30\n  on_exceed: run-all\n",
		"ignore:\n  - \".git/**\"\n  - \".skiptrace/**\"\noutputs:\n  - \"**/target/**\"\n",
		"always_run: [\"e2e/**\", \"**/integration/**\"]\nalways_skip:\n  - slow/**\n",
		"jobs: 2\nflaky:\n  window: 4\n",
		"observer: {kind: auto, helper_path: /usr/libexec/skiptrace/skiptrace-observer}\n",
		"{\"version\": 1, \"tests\": \"tests.json\"}\n",
		"commands:\n  - name: go/orders\n    argv: [go, test, \"-count=1\", ./orders]\n    cwd: .\n  - name: go\n    argv: [go, test, ./...]\n    cwd: .\n  - name: py\n    argv:\n      - python3\n      - -m\n      - pytest\n",
		"store:\n  path: \"/var/skiptrace\" # absolute\n",
		"note: \"hello\\nworld\"\nplain: yes\nflag: \"true\"\n",
		"n: 010\nhex: 0x10\nbig: 1_000\n",
		"argv: [go, test,\n  \"./orders\"]\n",
		"always_run: []\nalways_skip: []\noutputs:\n  - \"**/target/**\"\n  - \"**/build/**\"\n  - \"**/__pycache__/**\"\n",
		"commands:\n  - name: go/pkg/a\n    argv: [go, test, ./pkg/a]\n    cwd: .\n    lang: [go]\n",
	}
	for i, src := range cases {
		goVal, err := yamlValue([]byte(src))
		if err != nil {
			t.Fatalf("case %d go: %v\n%s", i, err, src)
		}
		dir := t.TempDir()
		path := filepath.Join(dir, "c.yaml")
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("python3", script, path).CombinedOutput()
		if err != nil {
			t.Fatalf("case %d python: %v\n%s\n%s", i, err, out, src)
		}
		if !jsonEqual(t, goVal, out) {
			t.Fatalf("case %d\ngo  %s\npy  %s\nsrc %s", i, mustJSON(goVal), out, src)
		}
	}
}

func jsonEqual(t *testing.T, goVal any, pyJSON []byte) bool {
	t.Helper()
	goJSON, err := json.Marshal(goVal)
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	if err := json.Unmarshal(goJSON, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(bytes.TrimSpace(pyJSON), &b); err != nil {
		t.Fatalf("python json: %v\n%s", err, pyJSON)
	}
	return reflect.DeepEqual(a, b)
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	return string(b)
}
