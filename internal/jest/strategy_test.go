package jest

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

func TestAppliesDirectJest(t *testing.T) {
	s := New()
	trueCases := [][]string{
		{"jest"},
		{"jest", "--coverage"},
		{"jest", "--watch"},
		{"/usr/local/bin/jest"},
		{`C:\bin\jest.cmd`},
		{"jest.cmd", "--onlyChanged"},
	}
	for _, argv := range trueCases {
		if !s.Applies(argv) {
			t.Fatalf("Applies(%#v) = false", argv)
		}
	}
	falseCases := [][]string{
		nil,
		{"node", "--test"},
		{"node", "--test", "a.test.js"},
		{"vitest", "run"},
		{"npm", "install"},
		{"pytest"},
	}
	for _, argv := range falseCases {
		if s.Applies(argv) {
			t.Fatalf("Applies(%#v) = true", argv)
		}
	}
}

func TestOwnsReadsTheCommandDirectory(t *testing.T) {
	s := New().(interface {
		Owns(string, model.Command) bool
	})
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"test":"vitest run"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	api := filepath.Join(root, "apps", "api")
	if err := os.MkdirAll(api, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(api, "package.json"), []byte(`{"scripts":{"test":"jest"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{
		{"npm", "test"},
		{"npm", "t"},
		{"npm", "run", "test"},
		{"pnpm", "test"},
		{"yarn", "test"},
		{"npm.cmd", "test"},
	} {
		if !s.Owns(root, model.Command{Argv: argv, Cwd: "apps/api"}) {
			t.Fatalf("Owns(%#v) = false", argv)
		}
	}
	if s.Owns(root, model.Command{Argv: []string{"pnpm", "test"}, Cwd: "."}) {
		t.Fatal("the root script is vitest")
	}
	if err := os.WriteFile(filepath.Join(api, "package.json"), []byte(`{"scripts":{"test":"jest && tsc"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if s.Owns(root, model.Command{Argv: []string{"npm", "test"}, Cwd: "apps/api"}) {
		t.Fatal("a script joined by && is not a single jest command")
	}
	if err := os.WriteFile(filepath.Join(api, "package.json"), []byte(`{"scripts":{"test":"node --test"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if s.Owns(root, model.Command{Argv: []string{"npm", "test"}, Cwd: "apps/api"}) {
		t.Fatal("node --test must stay with the node strategy")
	}
}

func TestSelectBlockedFlagsStayWhole(t *testing.T) {
	sel := New().(strategy.FileSelector)
	root := t.TempDir()
	for _, argv := range [][]string{
		{"jest", "--coverage"},
		{"jest", "--watch"},
		{"jest", "--watchAll"},
		{"jest", "--onlyChanged"},
		{"jest", "--shard", "1/2"},
		{"jest", "--not-a-jest-flag"},
	} {
		_, ok, err := sel.Select(context.Background(), root, model.Command{Argv: argv, Cwd: "."})
		if err != nil || ok {
			t.Fatalf("Select(%v) ok=%v err=%v", argv, ok, err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"test":"jest --coverage"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, ok, err := sel.Select(context.Background(), root, model.Command{Argv: []string{"npm", "test"}, Cwd: "."})
	if err != nil || ok {
		t.Fatalf("npm script coverage ok=%v err=%v", ok, err)
	}
}

func TestExpandReturnsTheCommand(t *testing.T) {
	cmd := model.Command{Name: "web", Argv: []string{"jest"}, Cwd: ".", Lang: []string{"js"}}
	got, err := New().Expand(context.Background(), t.TempDir(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], cmd) {
		t.Fatalf("expand: %#v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New().Expand(ctx, t.TempDir(), cmd); err == nil {
		t.Fatal("canceled context")
	}
}

func TestSelectCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := New().(strategy.FileSelector).Select(ctx, t.TempDir(), model.Command{Argv: []string{"jest"}})
	if err == nil {
		t.Fatal("canceled context")
	}
}

func TestPrepareConfigRejectsESMAndExtraProjects(t *testing.T) {
	project := map[string]any{
		"extensionsToTreatAsEsm": []any{".jsx"},
		"transform":              []any{},
		"testMatch":              []any{"**/*.test.js"},
	}
	if _, ok := prepareConfig([]map[string]any{project}, map[string]any{}); ok {
		t.Fatal("native ESM must stay whole")
	}
	two := []map[string]any{
		{"extensionsToTreatAsEsm": []any{}, "transform": []any{}, "testMatch": []any{"**/*.test.js"}},
		{"extensionsToTreatAsEsm": []any{}, "transform": []any{}, "testMatch": []any{"**/*.test.js"}},
	}
	if _, ok := prepareConfig(two, map[string]any{}); ok {
		t.Fatal("two projects must stay whole")
	}
	plain := map[string]any{
		"extensionsToTreatAsEsm": []any{},
		"transform":              []any{},
		"testMatch":              []any{"**/*.test.js"},
	}
	if _, ok := prepareConfig([]map[string]any{plain}, map[string]any{"collectCoverage": true}); ok {
		t.Fatal("coverage in the resolved config must stay whole")
	}
}

func TestPrepareConfigRewritesTransform(t *testing.T) {
	cfg, ok := prepareConfig([]map[string]any{{
		"cwd":                    "/tmp/app",
		"id":                     "abc",
		"extensionsToTreatAsEsm": []any{},
		"testMatch":              []any{"**/*.test.js"},
		"testRegex":              []any{},
		"setupFilesAfterEnv":     []any{"/tmp/app/user-setup.js"},
		"transform": []any{
			[]any{`\.[jt]sx?$`, "/tmp/app/node_modules/babel-jest/build/index.js", map[string]any{}},
		},
		"moduleNameMapper": []any{},
	}}, map[string]any{
		"maxWorkers":     float64(2),
		"updateSnapshot": "new",
		"forceExit":      false,
	})
	if !ok {
		t.Fatal("expected a config")
	}
	if _, exists := cfg["cwd"]; exists {
		t.Fatal("cwd is not a config key")
	}
	if _, exists := cfg["testRegex"]; exists {
		t.Fatal("empty testRegex must not be written next to testMatch")
	}
	transform, ok := cfg["transform"].(map[string]any)
	if !ok || len(transform) != 1 {
		t.Fatalf("transform: %#v", cfg["transform"])
	}
	setup, ok := cfg["setupFilesAfterEnv"].([]any)
	if !ok || len(setup) != 1 || setup[0] != "/tmp/app/user-setup.js" {
		t.Fatalf("setup: %#v", cfg["setupFilesAfterEnv"])
	}
	if cfg["maxWorkers"] != float64(2) {
		t.Fatalf("maxWorkers: %#v", cfg["maxWorkers"])
	}
	if _, exists := cfg["updateSnapshot"]; exists {
		t.Fatal(`updateSnapshot "new" is the default and is not a boolean`)
	}
}

func TestCollectUnionsWorkerFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("w-1.json", `{"v":1,"cwd":"/repo","files":{"a.test.js":["src/a.js","node_modules/x.js"]}}`)
	write("w-2.json", `{"v":1,"cwd":"/repo","files":{"a.test.js":["src/extra.js"],"b.test.js":["b.test.js"]}}`)
	write("jest-results.json", `{"testResults":[{"name":"/repo/a.test.js","status":"failed"},{"name":"/repo/b.test.js","status":"passed"}]}`)
	got, ok := selector{}.Collect(dir)
	if !ok {
		t.Fatal("collect")
	}
	a := got["a.test.js"]
	if !a.StatusKnown || a.Passed {
		t.Fatalf("a status: %+v", a)
	}
	if !reflect.DeepEqual(a.Paths, []string{"node_modules/x.js", "src/a.js", "src/extra.js"}) {
		t.Fatalf("a paths: %#v", a.Paths)
	}
	b := got["b.test.js"]
	if !b.StatusKnown || !b.Passed {
		t.Fatalf("b status: %+v", b)
	}
	found := false
	for _, p := range b.Paths {
		if p == "node_modules/x.js" {
			found = true
		}
		if p == "src/a.js" {
			t.Fatal("src/a.js must stay on the file that required it")
		}
	}
	if !found {
		t.Fatalf("node_modules path was not shared: %#v", b.Paths)
	}
}

func TestCollectRejectsUnknownJSON(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "other.json"), []byte(`{"hello":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := (selector{}).Collect(dir); ok {
		t.Fatal("unknown report")
	}
	if _, ok := (selector{}).Collect(filepath.Join(dir, "missing")); ok {
		t.Fatal("missing directory")
	}
}
