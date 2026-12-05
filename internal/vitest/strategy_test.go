package vitest

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

func TestIDAndFileSelector(t *testing.T) {
	s := New()
	if s.ID() != "vitest" {
		t.Fatalf("id %q", s.ID())
	}
	if _, ok := s.(strategy.FileSelector); !ok {
		t.Fatal("New must return a FileSelector")
	}
}

func TestExpandReturnsTheCommand(t *testing.T) {
	cmd := model.Command{Name: "web", Argv: []string{"vitest", "run"}, Cwd: "."}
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
		t.Fatal("canceled expand")
	}
}

func TestApplies(t *testing.T) {
	s := New()
	if s.Applies(nil) || s.Applies([]string{"node", "--test"}) || s.Applies([]string{"nodejs", "--test", "a.test.js"}) {
		t.Fatal("node --test must not apply")
	}
	if !s.Applies([]string{"vitest", "run"}) || !s.Applies([]string{"vitest"}) {
		t.Fatal("vitest binary")
	}
	if !s.Applies([]string{"vitest.cmd", "--run"}) || !s.Applies([]string{`C:\Tools\vitest.cmd`, "run"}) {
		t.Fatal("vitest.cmd")
	}
	if !s.Applies([]string{"/usr/local/bin/vitest", "run"}) {
		t.Fatal("path to vitest")
	}

	if !s.Applies([]string{"vitest", "run", "--coverage"}) {
		t.Fatal("a direct vitest command still applies when Select will leave it whole")
	}
	if s.Applies([]string{"pnpm", "test"}) || s.Applies([]string{"npm", "test"}) {
		t.Fatal("a package script is not decided from argv alone")
	}
}

func TestOwnsReadsTheCommandDirectory(t *testing.T) {
	s := New().(interface {
		Owns(string, model.Command) bool
	})
	root := t.TempDir()
	writeScript(t, root, "jest")
	web := filepath.Join(root, "apps", "web")
	if err := os.MkdirAll(web, 0o755); err != nil {
		t.Fatal(err)
	}
	writeScript(t, web, "vitest run")
	cmd := model.Command{Argv: []string{"pnpm", "test"}, Cwd: "apps/web"}
	if !s.Owns(root, cmd) {
		t.Fatal("apps/web script is vitest")
	}
	if s.Owns(root, model.Command{Argv: []string{"pnpm", "test"}, Cwd: "."}) {
		t.Fatal("the root script is jest, and the process directory is not consulted")
	}
	writeScript(t, web, "vitest run && tsc --noEmit")
	if s.Owns(root, cmd) {
		t.Fatal("shell operator")
	}
	writeScript(t, web, "node --test")
	if s.Owns(root, cmd) {
		t.Fatal("node --test script must stay with the Node strategy")
	}
	if s.Owns(root, model.Command{Argv: []string{"pnpm", "-r", "test"}, Cwd: "apps/web"}) {
		t.Fatal("workspace fanout")
	}
}

func TestSelectLeavesBlockedCommandsWhole(t *testing.T) {
	sel := New().(strategy.FileSelector)
	root := t.TempDir()
	ctx := context.Background()
	cases := []model.Command{
		{Argv: []string{"vitest", "run", "--coverage"}, Cwd: "."},
		{Argv: []string{"vitest", "--watch"}, Cwd: "."},
		{Argv: []string{"vitest"}, Cwd: "."},
		{Argv: []string{"vitest", "run", "--not-a-real-flag"}, Cwd: "."},
	}
	for _, cmd := range cases {
		_, ok, err := sel.Select(ctx, root, cmd)
		if err != nil || ok {
			t.Fatalf("Select(%v) ok=%v err=%v", cmd.Argv, ok, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := sel.Select(ctx, root, model.Command{Argv: []string{"vitest", "run"}, Cwd: "."})
	if err == nil {
		t.Fatal("canceled Select")
	}
}

func TestSelectMissingBinaryStaysWhole(t *testing.T) {
	root := t.TempDir()
	writeScript(t, root, "vitest run")
	sel := New().(strategy.FileSelector)
	_, ok, err := sel.Select(context.Background(), root, model.Command{Argv: []string{"npm", "test"}, Cwd: "."})
	if err != nil || ok {
		t.Fatalf("missing node_modules/.bin/vitest ok=%v err=%v", ok, err)
	}
}

func TestCollect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	body := `{
	  "b.test.js": {"paths": ["src/b.js", "src/b.js"], "passed": false, "statusKnown": true},
	  "./a.test.js": {"paths": ["src/only-a.js"], "passed": true, "statusKnown": true}
	}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok := (selector{}).Collect(path)
	if !ok {
		t.Fatal("collect")
	}
	a := got["a.test.js"]
	if !a.StatusKnown || !a.Passed || strings.Join(a.Paths, ",") != "src/only-a.js" {
		t.Fatalf("a: %+v", a)
	}
	b := got["b.test.js"]
	if !b.StatusKnown || b.Passed || strings.Join(b.Paths, ",") != "src/b.js" {
		t.Fatalf("b: %+v", b)
	}
	if _, ok := (selector{}).Collect(filepath.Join(t.TempDir(), "missing.json")); ok {
		t.Fatal("missing report")
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte(`{"../x": {"paths": [], "passed": true, "statusKnown": true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := (selector{}).Collect(bad); ok {
		t.Fatal("escaping path")
	}
}

func TestWrapperImportsUserConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wrapper.mjs")
	cfg := filepath.Join(dir, "vitest.config.ts")
	if err := writeWrapper(path, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if !strings.Contains(text, cfg) || !strings.Contains(text, "withReporter") {
		t.Fatalf("wrapper did not import the config:\n%s", text)
	}
}

func writeScript(t *testing.T, dir, script string) {
	t.Helper()
	quoted, err := json.Marshal(script)
	if err != nil {
		t.Fatal(err)
	}
	body := `{"scripts":{"test":` + string(quoted) + `}}`
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
