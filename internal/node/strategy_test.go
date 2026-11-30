package node

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/besmiralia/skiptrace/internal/model"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func expandCmd(t *testing.T, root string, cmd model.Command) []model.Command {
	t.Helper()
	got, err := New().Expand(context.Background(), root, cmd)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func assertSame(t *testing.T, got []model.Command, cmd model.Command) {
	t.Helper()
	if len(got) != 1 || !reflect.DeepEqual(got[0], cmd) {
		t.Fatalf("command changed:\n got %#v\nwant %#v", got, cmd)
	}
}

func assertCmds(t *testing.T, got, want []model.Command) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expanded:\n got %#v\nwant %#v", got, want)
	}
}

func TestID(t *testing.T) {
	if New().ID() != "node" {
		t.Fatalf("id %q", New().ID())
	}
}

func TestApplies(t *testing.T) {
	s := New()
	falseCases := [][]string{
		{"pytest"},
		{"pytest", "tests"},
		{"go", "test", "./..."},
		{"mvn", "test"},
		{"gradle", "test"},
		{"node"},
		{"node", "app.js"},
		{"npm", "install"},
		{"npm", "t", "--production"},
		{"pnpm", "install"},
		{"pnpm", "t"},
		{"yarn", "install"},
		{"yarn", "t"},
		nil,
	}
	for _, argv := range falseCases {
		if s.Applies(argv) {
			t.Fatalf("Applies(%#v) = true", argv)
		}
	}
	trueCases := [][]string{
		{"node", "--test"},
		{"nodejs", "--test", "a.test.js"},
		{"/usr/local/bin/node", "--test"},
		{"node", "--watch", "--test"},
		{"node", "--test", "--not-a-real-flag"},
		{"npm", "test"},
		{"npm", "t"},
		{"npm", "run", "test"},
		{"npm.cmd", "test"},
		{"npm", "--silent", "test", "--workspaces"},
		{"pnpm", "-r", "test"},
		{"pnpm", "--recursive", "run", "test"},
		{"pnpm.cmd", "test"},
		{"yarn", "test"},
		{"yarn", "run", "test"},
		{"yarn", "--silent", "workspaces", "foreach", "test"},
		{"yarn", "workspace", "pkg", "test"},
	}
	for _, argv := range trueCases {
		if !s.Applies(argv) {
			t.Fatalf("Applies(%#v) = false", argv)
		}
	}
}

func TestNodeDiscoversDefaultFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.test.js"), "")
	writeFile(t, filepath.Join(root, "b.test.js"), "")
	writeFile(t, filepath.Join(root, "c.test.ts"), "")
	writeFile(t, filepath.Join(root, "plain.js"), "")
	writeFile(t, filepath.Join(root, "node_modules", "pkg", "nope.test.js"), "")
	writeFile(t, filepath.Join(root, ".hidden", "nope.test.js"), "")
	writeFile(t, filepath.Join(root, "sub", "node_modules", "nope.test.js"), "")
	cmd := model.Command{
		Name: "node",
		Argv: []string{"node", "--test"},
		Cwd:  ".",
		Lang: []string{"node"},
	}
	got := expandCmd(t, root, cmd)
	want := []model.Command{
		{Name: "node/a.test.js", Argv: []string{"node", "--test", "a.test.js"}, Cwd: ".", Lang: []string{"node"}},
		{Name: "node/b.test.js", Argv: []string{"node", "--test", "b.test.js"}, Cwd: ".", Lang: []string{"node"}},
		{Name: "node/c.test.ts", Argv: []string{"node", "--test", "c.test.ts"}, Cwd: ".", Lang: []string{"node"}},
	}
	assertCmds(t, got, want)
	got[0].Lang[0] = "changed"
	if cmd.Lang[0] != "node" {
		t.Fatal("Lang slice was shared with the parent command")
	}
}

func TestNodeNoStripTypesOmitsTS(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.test.js"), "")
	writeFile(t, filepath.Join(root, "b.test.js"), "")
	writeFile(t, filepath.Join(root, "c.test.ts"), "")
	cmd := model.Command{
		Name: "node",
		Argv: []string{"node", "--test", "--no-experimental-strip-types"},
		Cwd:  ".",
	}
	got := expandCmd(t, root, cmd)
	want := []model.Command{
		{Name: "node/a.test.js", Argv: []string{"node", "--test", "--no-experimental-strip-types", "a.test.js"}, Cwd: "."},
		{Name: "node/b.test.js", Argv: []string{"node", "--test", "--no-experimental-strip-types", "b.test.js"}, Cwd: "."},
	}
	assertCmds(t, got, want)

	cmd.Argv = []string{"node", "--test", "--no-strip-types"}
	got = expandCmd(t, root, cmd)
	want = []model.Command{
		{Name: "node/a.test.js", Argv: []string{"node", "--test", "--no-strip-types", "a.test.js"}, Cwd: "."},
		{Name: "node/b.test.js", Argv: []string{"node", "--test", "--no-strip-types", "b.test.js"}, Cwd: "."},
	}
	assertCmds(t, got, want)
}

func TestNodeOneFileUnchanged(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "test", "app.test.ts"), "")
	writeFile(t, filepath.Join(root, "other.test.js"), "")
	cmd := model.Command{
		Name: "ts/node",
		Argv: []string{"node", "--test", "test/app.test.ts"},
		Cwd:  ".",
		Lang: []string{"typescript"},
	}
	assertSame(t, expandCmd(t, root, cmd), cmd)

	only := t.TempDir()
	writeFile(t, filepath.Join(only, "a.test.js"), "")
	one := model.Command{Name: "node", Argv: []string{"node", "--test"}, Cwd: "."}
	assertSame(t, expandCmd(t, only, one), one)
}

func TestNodeDirectoryPositionalUnchanged(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "test", "a.test.js"), "")
	writeFile(t, filepath.Join(root, "test", "b.test.js"), "")
	cmd := model.Command{Name: "node", Argv: []string{"node", "--test", "test"}, Cwd: "."}
	assertSame(t, expandCmd(t, root, cmd), cmd)
}

func TestNodeWatchUnchanged(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.test.js"), "")
	writeFile(t, filepath.Join(root, "b.test.js"), "")
	flags := [][]string{
		{"--watch"},
		{"--watch-path", "src"},
		{"--watch-kill-signal", "SIGTERM"},
		{"--watch-preserve-output"},
		{"--experimental-test-coverage"},
		{"--test-shard", "1/2"},
		{"--test-reporter-destination", "out.txt"},
		{"--redirect-warnings", "warn.txt"},
		{"--eval", "1"},
		{"-e", "1"},
		{"-p"},
		{"--print"},
		{"-c"},
		{"--check"},
		{"-h"},
		{"--help"},
		{"-v"},
		{"--version"},
		{"-i"},
		{"--interactive"},
		{"--cpu-prof"},
		{"--heap-prof"},
		{"--prof"},
		{"--build-snapshot"},
		{"--not-a-real-flag"},
	}
	for _, flag := range flags {
		argv := append([]string{"node"}, flag...)
		argv = append(argv, "--test")
		cmd := model.Command{Name: "node", Argv: argv, Cwd: "."}
		if !New().Applies(cmd.Argv) {
			t.Fatalf("Applies(%#v) = false", cmd.Argv)
		}
		assertSame(t, expandCmd(t, root, cmd), cmd)
	}
}

func TestNodeGlobPositional(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "test", "a.test.js"), "")
	writeFile(t, filepath.Join(root, "test", "nested", "c.test.js"), "")
	writeFile(t, filepath.Join(root, "test", "nope.js"), "")
	writeFile(t, filepath.Join(root, "other", "d.test.js"), "")
	writeFile(t, filepath.Join(root, "test", "skip.test.ts"), "")
	cmd := model.Command{
		Name: "node",
		Argv: []string{"node", "--test", "test/**/*.test.js"},
		Cwd:  ".",
	}
	got := expandCmd(t, root, cmd)
	want := []model.Command{
		{Name: "node/test/a.test.js", Argv: []string{"node", "--test", "test/a.test.js"}, Cwd: "."},
		{Name: "node/test/nested/c.test.js", Argv: []string{"node", "--test", "test/nested/c.test.js"}, Cwd: "."},
	}
	assertCmds(t, got, want)
}

func TestNodeKeepsValueFlags(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.test.js"), "")
	writeFile(t, filepath.Join(root, "b.test.js"), "")
	writeFile(t, filepath.Join(root, "register.mjs"), "")
	cmd := model.Command{
		Name: "node",
		Argv: []string{"node", "--allow-fs-read=*", "--import", "./register.mjs", "--test", "--test-name-pattern", "ok", "--experimental-unknown=1"},
		Cwd:  ".",
	}
	got := expandCmd(t, root, cmd)
	flags := []string{"--allow-fs-read=*", "--import", "./register.mjs", "--test", "--test-name-pattern", "ok", "--experimental-unknown=1"}
	want := []model.Command{
		{Name: "node/a.test.js", Argv: append(append([]string{"node"}, flags...), "a.test.js"), Cwd: "."},
		{Name: "node/b.test.js", Argv: append(append([]string{"node"}, flags...), "b.test.js"), Cwd: "."},
	}
	assertCmds(t, got, want)
}

func TestNodeExplicitFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "src", "app.js"), "")
	writeFile(t, filepath.Join(root, "src", "util.js"), "")
	cmd := model.Command{
		Name: "node",
		Argv: []string{"node", "src/app.js", "src/util.js", "--test"},
		Cwd:  ".",
	}
	got := expandCmd(t, root, cmd)
	want := []model.Command{
		{Name: "node/src/app.js", Argv: []string{"node", "--test", "src/app.js"}, Cwd: "."},
		{Name: "node/src/util.js", Argv: []string{"node", "--test", "src/util.js"}, Cwd: "."},
	}
	assertCmds(t, got, want)
}

func TestNodeBracketGlobAndEscapeStayWhole(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "sub", "a.test.js"), "")
	writeFile(t, filepath.Join(root, "sub", "b.test.js"), "")
	writeFile(t, filepath.Join(root, "outside.test.js"), "")
	bracket := model.Command{Name: "node", Argv: []string{"node", "--test", "sub/[ab].test.js"}, Cwd: "sub"}
	assertSame(t, expandCmd(t, root, bracket), bracket)

	escaped := model.Command{
		Name: "node",
		Argv: []string{"node", "--test", "a.test.js", "../outside.test.js"},
		Cwd:  "sub",
	}
	assertSame(t, expandCmd(t, root, escaped), escaped)

	missing := model.Command{Name: "node", Argv: []string{"node", "--test", "a.test.js", "missing.test.js"}, Cwd: "sub"}
	assertSame(t, expandCmd(t, root, missing), missing)
}

func TestDefaultPatterns(t *testing.T) {
	root := t.TempDir()
	keep := []string{
		"a.test.cjs",
		"a.test.cts",
		"a.test.js",
		"a.test.mjs",
		"a.test.mts",
		"a.test.ts",
		"b-test.js",
		"c_test.js",
		"test-bar.mts",
		"test-foo.js",
		"test.cts",
		"test.js",
		"test/nested.js",
		"z_test.ts",
	}
	drop := []string{
		"not-spec.spec.js",
		"plain.js",
		"contest.js",
		"test/readme.md",
		"tests/a.js",
		"node_modules/x.test.js",
		".dot/y.test.js",
		"foo.test.jsx",
	}
	for _, name := range append(append([]string{}, keep...), drop...) {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), "")
	}
	got := expandCmd(t, root, model.Command{Name: "node", Argv: []string{"node", "--test"}, Cwd: "."})
	if !reflect.DeepEqual(cmdFiles(got), keep) {
		t.Fatalf("patterns:\n got %#v\nwant %#v", cmdFiles(got), keep)
	}
	stripped := expandCmd(t, root, model.Command{
		Name: "node",
		Argv: []string{"node", "--no-experimental-strip-types", "--test"},
		Cwd:  ".",
	})
	wantJS := []string{
		"a.test.cjs",
		"a.test.js",
		"a.test.mjs",
		"b-test.js",
		"c_test.js",
		"test-foo.js",
		"test.js",
		"test/nested.js",
	}
	if !reflect.DeepEqual(cmdFiles(stripped), wantJS) {
		t.Fatalf("without typescript:\n got %#v\nwant %#v", cmdFiles(stripped), wantJS)
	}
}

func cmdFiles(cmds []model.Command) []string {
	var out []string
	for _, cmd := range cmds {
		out = append(out, cmd.Argv[len(cmd.Argv)-1])
	}
	return out
}

func TestNpmTestSplitsNodeScript(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "package.json"), `{
		"scripts": {"test": "node --test"}
	}`)
	writeFile(t, filepath.Join(root, "a.test.js"), "")
	writeFile(t, filepath.Join(root, "b.test.js"), "")
	want := []model.Command{
		{Name: "npm/a.test.js", Argv: []string{"node", "--test", "a.test.js"}, Cwd: ".", Lang: []string{"node"}},
		{Name: "npm/b.test.js", Argv: []string{"node", "--test", "b.test.js"}, Cwd: ".", Lang: []string{"node"}},
	}
	for _, argv := range [][]string{
		{"npm", "test"},
		{"npm", "t"},
		{"npm", "run", "test"},
	} {
		cmd := model.Command{Name: "npm", Argv: argv, Cwd: ".", Lang: []string{"node"}}
		assertCmds(t, expandCmd(t, root, cmd), want)
	}
}

func TestNpmQuotedScriptSplits(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "package.json"), `{
		"scripts": {"test": "node --test \"a.test.js\" \"b.test.js\""}
	}`)
	writeFile(t, filepath.Join(root, "a.test.js"), "")
	writeFile(t, filepath.Join(root, "b.test.js"), "")
	cmd := model.Command{Name: "npm", Argv: []string{"npm", "test"}, Cwd: "."}
	got := expandCmd(t, root, cmd)
	want := []model.Command{
		{Name: "npm/a.test.js", Argv: []string{"node", "--test", "a.test.js"}, Cwd: "."},
		{Name: "npm/b.test.js", Argv: []string{"node", "--test", "b.test.js"}, Cwd: "."},
	}
	assertCmds(t, got, want)
}

func TestNpmShellOperatorStaysWhole(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "package.json"), `{
		"scripts": {"test": "node --test a.test.js && node --test b.test.js"}
	}`)
	writeFile(t, filepath.Join(root, "a.test.js"), "")
	writeFile(t, filepath.Join(root, "b.test.js"), "")
	cmd := model.Command{Name: "npm", Argv: []string{"npm", "test"}, Cwd: "."}
	assertSame(t, expandCmd(t, root, cmd), cmd)
}

func TestNpmOneFileScriptUnchanged(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "package.json"), `{
		"scripts": {"test": "node --test test/app.test.js"}
	}`)
	writeFile(t, filepath.Join(root, "test", "app.test.js"), "")
	writeFile(t, filepath.Join(root, "other.test.js"), "")
	cmd := model.Command{Name: "node/npm", Argv: []string{"npm", "test"}, Cwd: ".", Lang: []string{"node"}}
	assertSame(t, expandCmd(t, root, cmd), cmd)

	tsRoot := t.TempDir()
	writeFile(t, filepath.Join(tsRoot, "package.json"), `{
		"scripts": {"test": "node --test test/app.test.ts"}
	}`)
	writeFile(t, filepath.Join(tsRoot, "test", "app.test.ts"), "")
	ts := model.Command{Name: "ts/npm", Argv: []string{"npm", "test"}, Cwd: ".", Lang: []string{"typescript"}}
	assertSame(t, expandCmd(t, tsRoot, ts), ts)
}

func TestNpmScriptDirectoryStaysWhole(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "package.json"), `{
		"scripts": {"test": "node --test test/"}
	}`)
	writeFile(t, filepath.Join(root, "test", "a.test.js"), "")
	writeFile(t, filepath.Join(root, "test", "b.test.js"), "")
	cmd := model.Command{Name: "npm", Argv: []string{"npm", "test"}, Cwd: "."}
	assertSame(t, expandCmd(t, root, cmd), cmd)
}

func TestNpmTestDoesNotFanOut(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "package.json"), `{
		"name": "root",
		"workspaces": ["packages/*"],
		"scripts": {"test": "node --test"}
	}`)
	writeFile(t, filepath.Join(root, "a.test.js"), "")
	writeFile(t, filepath.Join(root, "b.test.js"), "")
	writeFile(t, filepath.Join(root, "packages", "a", "package.json"), `{
		"name": "a",
		"scripts": {"test": "echo a"}
	}`)
	writeFile(t, filepath.Join(root, "packages", "a", "app.js"), "")
	cmd := model.Command{Name: "npm", Argv: []string{"npm", "test"}, Cwd: "."}
	got := expandCmd(t, root, cmd)
	want := []model.Command{
		{Name: "npm/a.test.js", Argv: []string{"node", "--test", "a.test.js"}, Cwd: "."},
		{Name: "npm/b.test.js", Argv: []string{"node", "--test", "b.test.js"}, Cwd: "."},
	}
	assertCmds(t, got, want)
}

func TestNpmWorkspaces(t *testing.T) {
	root := workspaceTree(t, false)
	cmd := model.Command{
		Name: "npm",
		Argv: []string{"npm", "test", "--workspaces"},
		Cwd:  ".",
		Lang: []string{"node"},
	}
	got := expandCmd(t, root, cmd)
	want := []model.Command{
		{Name: "npm/packages/a", Argv: []string{"npm", "test", "--workspace=packages/a"}, Cwd: ".", Lang: []string{"node"}},
		{Name: "npm/packages/b", Argv: []string{"npm", "test", "--workspace=packages/b"}, Cwd: ".", Lang: []string{"node"}},
	}
	assertCmds(t, got, want)
}

func TestNpmWorkspaceFlagsAndSelectors(t *testing.T) {
	root := workspaceTree(t, false)
	cmd := model.Command{
		Name: "npm",
		Argv: []string{"npm", "--silent", "-q", "--foo=bar", "test", "--workspaces"},
		Cwd:  ".",
	}
	got := expandCmd(t, root, cmd)
	want := []model.Command{
		{Name: "npm/packages/a", Argv: []string{"npm", "--silent", "-q", "--foo=bar", "test", "--workspace=packages/a"}, Cwd: "."},
		{Name: "npm/packages/b", Argv: []string{"npm", "--silent", "-q", "--foo=bar", "test", "--workspace=packages/b"}, Cwd: "."},
	}
	assertCmds(t, got, want)

	byName := model.Command{
		Name: "npm",
		Argv: []string{"npm", "test", "--workspace=a", "-w", "b"},
		Cwd:  ".",
	}
	got = expandCmd(t, root, byName)
	want = []model.Command{
		{Name: "npm/packages/a", Argv: []string{"npm", "test", "--workspace=packages/a"}, Cwd: "."},
		{Name: "npm/packages/b", Argv: []string{"npm", "test", "--workspace=packages/b"}, Cwd: "."},
	}
	assertCmds(t, got, want)
}

func TestNpmIncludeWorkspaceRoot(t *testing.T) {
	root := workspaceTree(t, false)
	cmd := model.Command{
		Name: "npm",
		Argv: []string{"npm", "test", "--workspaces", "--include-workspace-root"},
		Cwd:  ".",
	}
	got := expandCmd(t, root, cmd)
	want := []model.Command{
		{Name: "npm", Argv: []string{"npm", "test", "--workspace=."}, Cwd: "."},
		{Name: "npm/packages/a", Argv: []string{"npm", "test", "--workspace=packages/a"}, Cwd: "."},
		{Name: "npm/packages/b", Argv: []string{"npm", "test", "--workspace=packages/b"}, Cwd: "."},
	}
	assertCmds(t, got, want)
}

func TestNpmWorkspaceFileSplit(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "package.json"), `{
		"private": true,
		"workspaces": ["packages/*"]
	}`)
	writeFile(t, filepath.Join(root, "packages", "a", "package.json"), `{
		"name": "a",
		"scripts": {"test": "node --test"}
	}`)
	writeFile(t, filepath.Join(root, "packages", "a", "a.test.js"), "")
	writeFile(t, filepath.Join(root, "packages", "a", "b.test.js"), "")
	writeFile(t, filepath.Join(root, "packages", "b", "package.json"), `{
		"name": "b",
		"scripts": {"test": "echo b"}
	}`)
	cmd := model.Command{Name: "npm", Argv: []string{"npm", "test", "--workspaces"}, Cwd: "."}
	got := expandCmd(t, root, cmd)
	want := []model.Command{
		{Name: "npm/packages/a/a.test.js", Argv: []string{"node", "--test", "a.test.js"}, Cwd: "packages/a"},
		{Name: "npm/packages/a/b.test.js", Argv: []string{"node", "--test", "b.test.js"}, Cwd: "packages/a"},
		{Name: "npm/packages/b", Argv: []string{"npm", "test", "--workspace=packages/b"}, Cwd: "."},
	}
	assertCmds(t, got, want)
}

func TestPnpmRecursive(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "package.json"), `{
		"name": "root",
		"scripts": {"test": "echo root"}
	}`)
	writeFile(t, filepath.Join(root, "pnpm-workspace.yaml"), "# workspaces\npackages:\n  - \"packages/*\" # all\n\ncatalog:\n  foo: bar\n")
	writeFile(t, filepath.Join(root, "packages", "a", "package.json"), `{"name":"a","scripts":{"test":"echo a"}}`)
	writeFile(t, filepath.Join(root, "packages", "b", "package.json"), `{"name":"b","scripts":{"test":"echo b"}}`)
	writeFile(t, filepath.Join(root, "packages", "c", "package.json"), `{"name":"c"}`)
	writeFile(t, filepath.Join(root, "packages", ".hidden", "package.json"), `{"name":"hidden","scripts":{"test":"echo h"}}`)
	cmd := model.Command{Name: "pnpm", Argv: []string{"pnpm", "-r", "test"}, Cwd: ".", Lang: []string{"node"}}
	got := expandCmd(t, root, cmd)
	want := []model.Command{
		{Name: "pnpm/packages/a", Argv: []string{"pnpm", "--filter", "./packages/a", "test"}, Cwd: ".", Lang: []string{"node"}},
		{Name: "pnpm/packages/b", Argv: []string{"pnpm", "--filter", "./packages/b", "test"}, Cwd: ".", Lang: []string{"node"}},
	}
	assertCmds(t, got, want)

	silent := model.Command{Name: "pnpm", Argv: []string{"pnpm", "--silent", "-r", "test"}, Cwd: "."}
	got = expandCmd(t, root, silent)
	want = []model.Command{
		{Name: "pnpm/packages/a", Argv: []string{"pnpm", "--silent", "--filter", "./packages/a", "test"}, Cwd: "."},
		{Name: "pnpm/packages/b", Argv: []string{"pnpm", "--silent", "--filter", "./packages/b", "test"}, Cwd: "."},
	}
	assertCmds(t, got, want)
}

func TestPnpmFilter(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "pnpm-workspace.yaml"), "packages:\n  - packages/*\n")
	writeFile(t, filepath.Join(root, "packages", "a", "package.json"), `{"name":"a","scripts":{"test":"echo a"}}`)
	writeFile(t, filepath.Join(root, "packages", "b", "package.json"), `{"name":"b","scripts":{"test":"echo b"}}`)
	writeFile(t, filepath.Join(root, "packages", "c", "package.json"), `{"name":"c","scripts":{"test":"echo c"}}`)
	cmd := model.Command{
		Name: "pnpm",
		Argv: []string{"pnpm", "--filter", "./packages/a", "--filter", "./packages/b", "test"},
		Cwd:  ".",
	}
	got := expandCmd(t, root, cmd)
	want := []model.Command{
		{Name: "pnpm/packages/a", Argv: []string{"pnpm", "--filter", "./packages/a", "test"}, Cwd: "."},
		{Name: "pnpm/packages/b", Argv: []string{"pnpm", "--filter", "./packages/b", "test"}, Cwd: "."},
	}
	assertCmds(t, got, want)

	// -r with --filter also selects dependencies. Leave that combination whole.
	both := model.Command{Name: "pnpm", Argv: []string{"pnpm", "-r", "--filter", "./packages/a", "test"}, Cwd: "."}
	assertSame(t, expandCmd(t, root, both), both)
}

func TestPnpmAnchorDoesNotSplit(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "pnpm-workspace.yaml"), "packages:\n  - &pkg packages/*\n")
	writeFile(t, filepath.Join(root, "packages", "a", "package.json"), `{"name":"a","scripts":{"test":"echo a"}}`)
	writeFile(t, filepath.Join(root, "packages", "b", "package.json"), `{"name":"b","scripts":{"test":"echo b"}}`)
	cmd := model.Command{Name: "pnpm", Argv: []string{"pnpm", "-r", "test"}, Cwd: "."}
	assertSame(t, expandCmd(t, root, cmd), cmd)

	brace := t.TempDir()
	writeFile(t, filepath.Join(brace, "pnpm-workspace.yaml"), "packages:\n  - \"packages/{a,b}\"\n")
	writeFile(t, filepath.Join(brace, "packages", "a", "package.json"), `{"name":"a","scripts":{"test":"echo a"}}`)
	writeFile(t, filepath.Join(brace, "packages", "b", "package.json"), `{"name":"b","scripts":{"test":"echo b"}}`)
	braced := model.Command{Name: "pnpm", Argv: []string{"pnpm", "-r", "test"}, Cwd: "."}
	assertSame(t, expandCmd(t, brace, braced), braced)
}

func TestYarnWorkspaces(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "package.json"), `{
		"private": true,
		"workspaces": {"packages": ["packages/*"]}
	}`)
	writeFile(t, filepath.Join(root, "packages", "a", "package.json"), `{"name":"a","scripts":{"test":"echo a"}}`)
	writeFile(t, filepath.Join(root, "packages", "b", "package.json"), `{"name":"b","scripts":{"test":"echo b"}}`)
	writeFile(t, filepath.Join(root, "packages", "c", "package.json"), `{"name":"c"}`)
	writeFile(t, filepath.Join(root, "packages", ".hidden", "package.json"), `{"name":"hidden","scripts":{"test":"echo h"}}`)
	cmd := model.Command{Name: "yarn", Argv: []string{"yarn", "workspaces", "foreach", "test"}, Cwd: ".", Lang: []string{"node"}}
	got := expandCmd(t, root, cmd)
	want := []model.Command{
		{Name: "yarn/packages/a", Argv: []string{"yarn", "workspace", "a", "test"}, Cwd: ".", Lang: []string{"node"}},
		{Name: "yarn/packages/b", Argv: []string{"yarn", "workspace", "b", "test"}, Cwd: ".", Lang: []string{"node"}},
	}
	assertCmds(t, got, want)

	silent := model.Command{Name: "yarn", Argv: []string{"yarn", "--silent", "workspaces", "run", "test"}, Cwd: "."}
	got = expandCmd(t, root, silent)
	want = []model.Command{
		{Name: "yarn/packages/a", Argv: []string{"yarn", "--silent", "workspace", "a", "test"}, Cwd: "."},
		{Name: "yarn/packages/b", Argv: []string{"yarn", "--silent", "workspace", "b", "test"}, Cwd: "."},
	}
	assertCmds(t, got, want)
}

func TestYarnForeachOptionsStayWhole(t *testing.T) {
	root := workspaceTree(t, false)
	for _, option := range []string{"--include={a,b}", "--parallel=true"} {
		cmd := model.Command{Name: "yarn", Argv: []string{"yarn", "workspaces", "foreach", option, "run", "test"}, Cwd: "."}
		assertSame(t, expandCmd(t, root, cmd), cmd)
	}
}

func TestYarnMissingNameDoesNotSplit(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "package.json"), `{"private":true,"workspaces":["packages/*"]}`)
	writeFile(t, filepath.Join(root, "packages", "a", "package.json"), `{"scripts":{"test":"echo a"}}`)
	writeFile(t, filepath.Join(root, "packages", "b", "package.json"), `{"name":"b","scripts":{"test":"echo b"}}`)
	cmd := model.Command{Name: "yarn", Argv: []string{"yarn", "workspaces", "foreach", "run", "test"}, Cwd: "."}
	assertSame(t, expandCmd(t, root, cmd), cmd)
}

func TestExpandCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New().Expand(ctx, t.TempDir(), model.Command{
		Name: "node",
		Argv: []string{"node", "--test"},
		Cwd:  ".",
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestExpandLeavesOtherPrograms(t *testing.T) {
	cmd := model.Command{Name: "py", Argv: []string{"pytest", "tests"}, Cwd: "."}
	assertSame(t, expandCmd(t, t.TempDir(), cmd), cmd)
}

// workspaceTree is an npm/yarn workspace root with packages a and b (test
// scripts), c (no test script), a dot package, and a root test script.
func workspaceTree(t *testing.T, objectForm bool) string {
	t.Helper()
	root := t.TempDir()
	workspaces := `["packages/*"]`
	if objectForm {
		workspaces = `{"packages":["packages/*"]}`
	}
	writeFile(t, filepath.Join(root, "package.json"), `{
		"name": "root",
		"workspaces": `+workspaces+`,
		"scripts": {"test": "echo root"}
	}`)
	writeFile(t, filepath.Join(root, "packages", "a", "package.json"), `{"name":"a","scripts":{"test":"echo a"}}`)
	writeFile(t, filepath.Join(root, "packages", "b", "package.json"), `{"name":"b","scripts":{"test":"echo b"}}`)
	writeFile(t, filepath.Join(root, "packages", "c", "package.json"), `{"name":"c"}`)
	writeFile(t, filepath.Join(root, "packages", ".hidden", "package.json"), `{"name":"hidden","scripts":{"test":"echo hidden"}}`)
	writeFile(t, filepath.Join(root, "packages", "a", "nested", "package.json"), `{"name":"nested","scripts":{"test":"echo nested"}}`)
	return root
}
