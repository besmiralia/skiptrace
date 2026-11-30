package python

import (
	"context"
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

func touch(t *testing.T, root string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		writeFile(t, filepath.Join(root, filepath.FromSlash(rel)), "def test_ok():\n    pass\n")
	}
}

func equalCommands(t *testing.T, got, want []model.Command) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expanded:\n got %#v\nwant %#v", got, want)
	}
}

func assertUnchanged(t *testing.T, root string, cmd model.Command) {
	t.Helper()
	got, err := New().Expand(context.Background(), root, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], cmd) {
		t.Fatalf("command changed:\n got %#v\nwant %#v", got, cmd)
	}
}

func TestApplies(t *testing.T) {
	s := New()
	if s.ID() != "python" {
		t.Fatalf("id %q", s.ID())
	}
	if s.Applies([]string{"go", "test", "./..."}) {
		t.Fatal("go test is not python")
	}
	if !s.Applies([]string{"pytest", "tests"}) {
		t.Fatal("pytest tests")
	}
	if !s.Applies([]string{"python3", "-m", "pytest"}) {
		t.Fatal("python3 -m pytest")
	}
	yes := [][]string{
		{"py.test", "-q"},
		{"pytest3"},
		{"/usr/bin/pytest", "tests"},
		{"python3", "-B", "-E", "-s", "-m", "pytest"},
		{"python3", "-X", "dev", "-m", "pytest"},
		{"python3", "-Xdev", "-m", "unittest"},
		{"python3", "-OO", "-m", "unittest", "discover"},
		{"python3.12", "-m", "pytest"},
		{"python2.7", "-m", "unittest"},
		{"pypy3", "-W", "error", "-m", "pytest"},
		{"pytest", "--not-a-real-flag"},
		{"pytest", "--junitxml=out.xml"},
		{"python3", "-m", "unittest"},
	}
	for _, argv := range yes {
		if !s.Applies(argv) {
			t.Fatalf("Applies false for %q", argv)
		}
	}
	no := [][]string{
		{"mvn", "test"},
		{"node", "--test"},
		{"npm", "test"},
		{"python3", "-m", "pip"},
		{"python3", "-q", "-m", "pytest"},
		{"python3.12.1", "-m", "pytest"},
		{"python3", "pytest"},
		{"unittest", "discover"},
		{"go", "test", "./..."},
	}
	for _, argv := range no {
		if s.Applies(argv) {
			t.Fatalf("Applies true for %q", argv)
		}
	}
}

func TestExpandPytestDirectory(t *testing.T) {
	root := t.TempDir()
	touch(t, root,
		"tests/test_a.py",
		"tests/test_b.py",
		"tests/helper.py",
		"tests/build/test_c.py",
		"tests/dist/test_d.py",
		"tests/venv/test_v.py",
		"tests/CVS/test_cvs.py",
		"tests/_darcs/test_darcs.py",
		"tests/foo.egg/test_egg.py",
		"tests/{arch}/test_arch.py",
		"tests/node_modules/test_n.py",
		"tests/.hidden/test_h.py",
		"tests/__pycache__/test_p.py",
		"test_root.py",
	)
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "-q", "tests"},
		Cwd:  ".",
		Lang: []string{"python"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []model.Command{
		{
			Name: "py/tests/test_a.py",
			Argv: []string{"pytest", "-q", "tests/test_a.py"},
			Cwd:  ".",
			Lang: []string{"python"},
		},
		{
			Name: "py/tests/test_b.py",
			Argv: []string{"pytest", "-q", "tests/test_b.py"},
			Cwd:  ".",
			Lang: []string{"python"},
		},
	}
	equalCommands(t, got, want)
}

func TestExpandOneFileUnchanged(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/test_a.py", "tests/helper.py")
	cmd := model.Command{
		Name: "py",
		Argv: []string{"pytest", "-q", "tests"},
		Cwd:  ".",
		Lang: []string{"python"},
	}
	assertUnchanged(t, root, cmd)
}

func TestExpandUnittestDiscoverOneFile(t *testing.T) {
	root := t.TempDir()
	touch(t, root,
		"tests/__init__.py",
		"tests/test_app.py",
		"tests/testapp.py",
		"tests/node_modules/test_nm.py",
		"tests/.hidden/test_hid.py",
		"tests/__pycache__/test_cache.py",
	)
	cmd := model.Command{
		Name: "py/unit",
		Argv: []string{"python3", "-m", "unittest", "discover", "-s", "tests", "-p", "test_*.py"},
		Cwd:  ".",
		Lang: []string{"python"},
	}
	assertUnchanged(t, root, cmd)
}

func TestExpandUnittestDiscoverTwoFiles(t *testing.T) {
	root := t.TempDir()
	touch(t, root,
		"tests/__init__.py",
		"tests/test_a.py",
		"tests/test_b.py",
		"tests/testapp.py",
		"tests/helper.py",
		"tests/node_modules/test_nm.py",
		"tests/.hidden/test_hid.py",
		"tests/__pycache__/test_cache.py",
	)
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"python3", "-m", "unittest", "discover", "-q", "-s", "tests", "-t", ".", "-p", "test_*.py"},
		Cwd:  ".",
		Lang: []string{"python"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []model.Command{
		{
			Name: "py/tests/test_a.py",
			Argv: []string{"python3", "-m", "unittest", "-q", "tests/test_a.py"},
			Cwd:  ".",
			Lang: []string{"python"},
		},
		{
			Name: "py/tests/test_b.py",
			Argv: []string{"python3", "-m", "unittest", "-q", "tests/test_b.py"},
			Cwd:  ".",
			Lang: []string{"python"},
		},
	}
	equalCommands(t, got, want)
}

func TestExpandUnittestDiscoveryPreservesImportRoot(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/__init__.py", "tests/test_a.py", "tests/test_b.py", "tests/helper.py")
	for _, argv := range [][]string{
		{"python3", "-m", "unittest", "discover", "-s", "tests"},
		{"python3", "-m", "unittest", "discover", "-s", "tests", "-t", "tests"},
		{"python3", "-P", "-m", "unittest", "discover", "-s", "tests", "-t", "."},
	} {
		assertUnchanged(t, root, model.Command{Name: "py", Argv: argv, Cwd: "."})
	}
}

func TestPythonFailFastStaysWhole(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/__init__.py", "tests/test_a.py", "tests/test_b.py")
	for _, argv := range [][]string{
		{"pytest", "-qx", "tests"},
		{"pytest", "--exitfirst", "tests"},
		{"pytest", "--maxfail=2", "tests"},
		{"pytest", "--maxfail", "2", "tests"},
		{"python3", "-m", "unittest", "discover", "-s", "tests", "-t", ".", "-f"},
		{"python3", "-m", "unittest", "--failfast", "tests/test_a.py", "tests/test_b.py"},
	} {
		assertUnchanged(t, root, model.Command{Name: "py", Argv: argv, Cwd: "."})
	}
	cmd := model.Command{Name: "py", Argv: []string{"pytest", "tests"}, Cwd: "."}
	t.Run("environment addopts", func(t *testing.T) {
		t.Setenv("PYTEST_ADDOPTS", "-q --maxfail 2")
		assertUnchanged(t, root, cmd)
	})
	writeFile(t, filepath.Join(root, "pytest.ini"), "[pytest]\naddopts = -x\n")
	assertUnchanged(t, root, cmd)
}

func TestExpandUnknownPytestFlag(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/test_a.py", "tests/test_b.py")
	cmd := model.Command{
		Name: "py",
		Argv: []string{"pytest", "--not-a-real-flag", "tests"},
		Cwd:  ".",
	}
	if !New().Applies(cmd.Argv) {
		t.Fatal("unknown flag is still pytest")
	}
	assertUnchanged(t, root, cmd)

	short := model.Command{Name: "py", Argv: []string{"pytest", "-z", "tests"}, Cwd: "."}
	assertUnchanged(t, root, short)
}

func TestExpandJUnitXML(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/test_a.py", "tests/test_b.py")
	cmd := model.Command{
		Name: "py",
		Argv: []string{"pytest", "--junitxml=out.xml", "tests"},
		Cwd:  ".",
	}
	if !New().Applies(cmd.Argv) {
		t.Fatal("junitxml is still pytest")
	}
	assertUnchanged(t, root, cmd)
}

func TestExpandPytestIniPythonFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "pytest.ini"), "# unit\n[pytest]\npython_files = check_*.py\n")
	touch(t, root,
		"tests/check_a.py",
		"tests/check_b.py",
		"tests/test_a.py",
		"tests/test_b.py",
		"tests/helper.py",
	)
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "-q", "tests"},
		Cwd:  ".",
		Lang: []string{"python"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []model.Command{
		{
			Name: "py/tests/check_a.py",
			Argv: []string{"pytest", "-q", "tests/check_a.py"},
			Cwd:  ".",
			Lang: []string{"python"},
		},
		{
			Name: "py/tests/check_b.py",
			Argv: []string{"pytest", "-q", "tests/check_b.py"},
			Cwd:  ".",
			Lang: []string{"python"},
		},
	}
	equalCommands(t, got, want)
}

func TestExpandIgnore(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/test_a.py", "tests/test_b.py", "tests/test_c.py")
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "-q", "--ignore=tests/test_b.py", "tests"},
		Cwd:  ".",
		Lang: []string{"python"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []model.Command{
		{
			Name: "py/tests/test_a.py",
			Argv: []string{"pytest", "-q", "--ignore=tests/test_b.py", "tests/test_a.py"},
			Cwd:  ".",
			Lang: []string{"python"},
		},
		{
			Name: "py/tests/test_c.py",
			Argv: []string{"pytest", "-q", "--ignore=tests/test_b.py", "tests/test_c.py"},
			Cwd:  ".",
			Lang: []string{"python"},
		},
	}
	equalCommands(t, got, want)
}

func TestExpandTwoExplicitFiles(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/test_a.py", "tests/helper.py", "tests/test_b.py")
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "-q", "tests/test_a.py", "tests/helper.py"},
		Cwd:  ".",
		Lang: []string{"python"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []model.Command{
		{
			Name: "py/tests/helper.py",
			Argv: []string{"pytest", "-q", "tests/helper.py"},
			Cwd:  ".",
			Lang: []string{"python"},
		},
		{
			Name: "py/tests/test_a.py",
			Argv: []string{"pytest", "-q", "tests/test_a.py"},
			Cwd:  ".",
			Lang: []string{"python"},
		},
	}
	equalCommands(t, got, want)
}

func TestExpandNodeID(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/test_a.py", "tests/test_b.py")
	cmd := model.Command{
		Name: "py",
		Argv: []string{"pytest", "tests/test_a.py::test_one", "tests/test_b.py"},
		Cwd:  ".",
	}
	assertUnchanged(t, root, cmd)
}

func TestExpandCanceled(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/test_a.py", "tests/test_b.py")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := New().Expand(ctx, root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "tests"},
		Cwd:  ".",
	})
	if err != ctx.Err() || got != nil {
		t.Fatalf("Expand err=%v got=%#v, want %v", err, got, ctx.Err())
	}
	if !New().Applies([]string{"pytest", "tests"}) {
		t.Fatal("Applies does not take a context and still recognizes pytest")
	}
}

func TestExpandPytestRecurses(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/sub/test_a.py", "tests/sub/test_b.py", "tests/sub/helper.py")
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "-q", "tests"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "py/tests/sub/test_a.py" || got[1].Name != "py/tests/sub/test_b.py" {
		t.Fatalf("recursion: %#v", got)
	}
	if !reflect.DeepEqual(got[0].Argv, []string{"pytest", "-q", "tests/sub/test_a.py"}) {
		t.Fatalf("argv %#v", got[0].Argv)
	}
}

func TestExpandUnderscoreTests(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "a_test.py", "b_test.py", "helper.py")
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "-q"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []model.Command{
		{Name: "py/a_test.py", Argv: []string{"pytest", "-q", "a_test.py"}, Cwd: "."},
		{Name: "py/b_test.py", Argv: []string{"pytest", "-q", "b_test.py"}, Cwd: "."},
	}
	equalCommands(t, got, want)
}

func TestExpandCwd(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "test_root.py", "pkg/test_a.py", "pkg/test_b.py")
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "-q"},
		Cwd:  "pkg",
		Lang: []string{"python"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []model.Command{
		{Name: "py/test_a.py", Argv: []string{"pytest", "-q", "test_a.py"}, Cwd: "pkg", Lang: []string{"python"}},
		{Name: "py/test_b.py", Argv: []string{"pytest", "-q", "test_b.py"}, Cwd: "pkg", Lang: []string{"python"}},
	}
	equalCommands(t, got, want)
}

func TestExpandLauncherPrefix(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/test_a.py", "tests/test_b.py")
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"python3", "-B", "-m", "pytest", "-q", "tests"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %#v", got)
	}
	want := []string{"python3", "-B", "-m", "pytest", "-q", "tests/test_a.py"}
	if !reflect.DeepEqual(got[0].Argv, want) {
		t.Fatalf("argv %#v", got[0].Argv)
	}
}

func TestExpandShortClusters(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/test_a.py", "tests/test_b.py")
	cases := []struct {
		argv []string
		flag []string
	}{
		{[]string{"pytest", "-qvs", "tests"}, []string{"-qvs"}},
		{[]string{"pytest", "-kexpr", "tests"}, []string{"-kexpr"}},
		{[]string{"pytest", "-ra", "tests"}, []string{"-ra"}},
		{[]string{"pytest", "-k", "expr", "tests"}, []string{"-k", "expr"}},
		{[]string{"pytest", "--tb=short", "tests"}, []string{"--tb=short"}},
		{[]string{"pytest", "--tb", "short", "tests"}, []string{"--tb", "short"}},
		{[]string{"pytest", "--custom=1", "-q", "tests"}, []string{"--custom=1", "-q"}},
	}
	for _, tc := range cases {
		got, err := New().Expand(context.Background(), root, model.Command{
			Name: "py",
			Argv: tc.argv,
			Cwd:  ".",
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 {
			t.Fatalf("%q did not split: %#v", tc.argv, got)
		}
		want := append(append([]string{"pytest"}, tc.flag...), "tests/test_a.py")
		if !reflect.DeepEqual(got[0].Argv, want) {
			t.Fatalf("%q argv\n got %#v\nwant %#v", tc.argv, got[0].Argv, want)
		}
	}
}

func TestExpandIgnoreDirectoryAndGlob(t *testing.T) {
	root := t.TempDir()
	touch(t, root,
		"tests/test_a.py",
		"tests/test_b.py",
		"tests/test_c.py",
		"tests/sub/test_b.py",
		"tests/sub/test_c.py",
	)
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "--ignore", "tests/sub", "tests"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Name != "py/tests/test_a.py" || got[2].Name != "py/tests/test_c.py" {
		t.Fatalf("directory ignore: %#v", got)
	}
	if !reflect.DeepEqual(got[0].Argv, []string{"pytest", "--ignore", "tests/sub", "tests/test_a.py"}) {
		t.Fatalf("argv %#v", got[0].Argv)
	}

	globbed, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "--ignore-glob=test_b.py", "tests"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	var globNames []string
	for _, cmd := range globbed {
		globNames = append(globNames, cmd.Name)
	}
	// test_b.py matches the base name at any depth. sub/test_c.py does not.
	wantGlob := []string{"py/tests/sub/test_c.py", "py/tests/test_a.py", "py/tests/test_c.py"}
	if !reflect.DeepEqual(globNames, wantGlob) {
		t.Fatalf("ignore-glob base name: %#v", globbed)
	}

	slashed, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "--ignore-glob=tests/sub/*", "tests"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(slashed) != 3 || slashed[0].Name != "py/tests/test_a.py" || slashed[2].Name != "py/tests/test_c.py" {
		t.Fatalf("ignore-glob path: %#v", slashed)
	}
}

func TestExpandTestpaths(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "pytest.ini"), "[pytest]\ntestpaths = tests\n")
	touch(t, root, "tests/test_a.py", "tests/test_b.py", "test_root.py", "tests/helper.py")
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "-q"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Argv[len(got[0].Argv)-1] != "tests/test_a.py" || got[1].Argv[len(got[1].Argv)-1] != "tests/test_b.py" {
		t.Fatalf("testpaths: %#v", got)
	}
}

func TestExpandParentConfigAndRepoBoundary(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "pytest.ini"), "[pytest]\npython_files = check_*.py\n")
	touch(t, root, "pkg/check_a.py", "pkg/check_b.py", "pkg/test_a.py")
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "-q"},
		Cwd:  "pkg",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "py/check_a.py" || got[1].Name != "py/check_b.py" || got[0].Cwd != "pkg" {
		t.Fatalf("parent config: %#v", got)
	}

	// The config above pkg must not be visible when pkg is the repository root.
	sub := filepath.Join(root, "pkg")
	bounded, err := New().Expand(context.Background(), sub, model.Command{
		Name: "py",
		Argv: []string{"pytest", "-q"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bounded) != 1 || !reflect.DeepEqual(bounded[0].Argv, []string{"pytest", "-q"}) {
		t.Fatalf("config above repoRoot: %#v", bounded)
	}
}

func TestExpandPytestIniWinsAndAddopts(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "pytest.ini"), "[pytest]\npython_files = from_ini_*.py\n")
	writeFile(t, filepath.Join(root, "pyproject.toml"), "[tool.pytest.ini_options]\npython_files = [\"from_toml_*.py\"]\n")
	touch(t, root, "from_ini_a.py", "from_ini_b.py", "from_toml_a.py")
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "py/from_ini_a.py" || got[1].Name != "py/from_ini_b.py" {
		t.Fatalf("ini should win: %#v", got)
	}

	writeFile(t, filepath.Join(root, "pytest.ini"), "[pytest]\naddopts = --ignore=test_b.py\n")
	touch(t, root, "test_a.py", "test_b.py", "test_c.py")
	ignored, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ignored) != 2 || ignored[0].Name != "py/test_a.py" || ignored[1].Name != "py/test_c.py" {
		t.Fatalf("addopts ignore: %#v", ignored)
	}
	if !reflect.DeepEqual(ignored[0].Argv, []string{"pytest", "test_a.py"}) {
		t.Fatalf("addopts must not be copied onto the child: %#v", ignored[0].Argv)
	}

	writeFile(t, filepath.Join(root, "pytest.ini"), "[pytest]\naddopts = -q > out\n")
	shell := model.Command{Name: "py", Argv: []string{"pytest"}, Cwd: "."}
	assertUnchanged(t, root, shell)

	writeFile(t, filepath.Join(root, "pytest.ini"), "[pytest]\naddopts = tests\n")
	paths := model.Command{Name: "py", Argv: []string{"pytest", "-q"}, Cwd: "."}
	assertUnchanged(t, root, paths)
}

func TestExpandPyprojectAndNorecurse(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "pyproject.toml"), "[project]\nname = \"demo\"\n\n[tool.pytest.ini_options]\npython_files = [\"check_*.py\"]\nminversion = \"7.0\"\n")
	touch(t, root, "tests/check_a.py", "tests/check_b.py", "tests/test_a.py")
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "-q", "tests"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "py/tests/check_a.py" || got[1].Name != "py/tests/check_b.py" {
		t.Fatalf("pyproject: %#v", got)
	}

	writeFile(t, filepath.Join(root, "pyproject.toml"), "[tool.pytest.ini_options]\naddopts = {x = 1}\n")
	inline := model.Command{Name: "py", Argv: []string{"pytest", "tests"}, Cwd: "."}
	assertUnchanged(t, root, inline)

	writeFile(t, filepath.Join(root, "pyproject.toml"), "[tool.pytest.ini_options]\naddopts = \"\"\"\n-q\n\"\"\"\n")
	multi := model.Command{Name: "py", Argv: []string{"pytest", "tests"}, Cwd: "."}
	assertUnchanged(t, root, multi)

	writeFile(t, filepath.Join(root, "pytest.ini"), "[pytest]\nnorecursedirs = tempdir\n")
	touch(t, root,
		"tests/test_a.py",
		"tests/build/test_b.py",
		"tests/.hid/test_e.py",
		"tests/tempdir/test_c.py",
		"tests/__pycache__/test_d.py",
	)
	// python_files is no longer overridden; remove the pyproject so pytest.ini wins.
	if err := os.Remove(filepath.Join(root, "pyproject.toml")); err != nil {
		t.Fatal(err)
	}
	over, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"pytest", "tests"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantNames := []string{
		"py/tests/.hid/test_e.py",
		"py/tests/build/test_b.py",
		"py/tests/test_a.py",
	}
	var names []string
	for _, cmd := range over {
		names = append(names, cmd.Name)
	}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("norecursedirs override: %#v", over)
	}
}

func TestExpandUnittestSelection(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/test_a.py", "tests/test_b.py", "tests/__init__.py")
	bare := model.Command{
		Name: "py",
		Argv: []string{"python3", "-m", "unittest"},
		Cwd:  ".",
	}
	assertUnchanged(t, root, bare)

	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"python3", "-m", "unittest", "-q", "tests/test_a.py", "tests/test_b.py"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !reflect.DeepEqual(got[0].Argv, []string{"python3", "-m", "unittest", "-q", "tests/test_a.py"}) {
		t.Fatalf("file args: %#v", got)
	}

	dotted, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"python3", "-m", "unittest", "tests.test_a", "tests.test_b"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(dotted) != 2 || dotted[0].Argv[len(dotted[0].Argv)-1] != "tests/test_a.py" || dotted[1].Argv[len(dotted[1].Argv)-1] != "tests/test_b.py" {
		t.Fatalf("dotted: %#v", dotted)
	}

	classArg := model.Command{
		Name: "py",
		Argv: []string{"python3", "-m", "unittest", "tests.test_a.TestA", "tests.test_b"},
		Cwd:  ".",
	}
	assertUnchanged(t, root, classArg)

	missing := model.Command{
		Name: "py",
		Argv: []string{"python3", "-m", "unittest", "tests.missing_a", "tests.missing_b"},
		Cwd:  ".",
	}
	assertUnchanged(t, root, missing)
}

func TestExpandUnittestDiscoverExtras(t *testing.T) {
	root := t.TempDir()
	touch(t, root, "tests/__init__.py", "tests/test_a.py", "tests/build/__init__.py", "tests/build/test_b.py")
	got, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"python3", "-m", "unittest", "discover", "-s", "tests", "-t", ".", "-p", "test_*.py"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "py/tests/build/test_b.py" || got[1].Name != "py/tests/test_a.py" {
		t.Fatalf("build is not skipped for unittest: %#v", got)
	}

	top := model.Command{
		Name: "py",
		Argv: []string{"python3", "-m", "unittest", "discover", "-s", "tests", "-t", "other", "-p", "test_*.py"},
		Cwd:  ".",
	}
	assertUnchanged(t, root, top)

	pat := model.Command{
		Name: "py",
		Argv: []string{"python3", "-m", "unittest", "discover", "-s", "tests", "-t", ".", "-p", "test_[ab].py"},
		Cwd:  ".",
	}
	assertUnchanged(t, root, pat)

	kept, err := New().Expand(context.Background(), root, model.Command{
		Name: "py",
		Argv: []string{"python3", "-m", "unittest", "discover", "-v", "--locals", "-k", "pat", "-s", "tests", "-t", ".", "-p", "test_*.py"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantArgv := []string{"python3", "-m", "unittest", "-v", "--locals", "-k", "pat", "tests/build/test_b.py"}
	if len(kept) != 2 || !reflect.DeepEqual(kept[0].Argv, wantArgv) {
		t.Fatalf("kept flags: %#v", kept)
	}
}

func TestParseINIAndTOML(t *testing.T) {
	m, err := parseINI("# c\n[pytest]\npython_files =\n    check_*.py\naddopts = -k \"not slow\"\n", "pytest")
	if err != nil {
		t.Fatal(err)
	}
	s, err := settingsFromINI(m)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.pythonFiles, []string{"check_*.py"}) || !s.hasFiles {
		t.Fatalf("python_files %#v", s.pythonFiles)
	}
	if !reflect.DeepEqual(s.addopts, []string{"-k", "not slow"}) {
		t.Fatalf("addopts %#v", s.addopts)
	}
	if _, err := splitAddopts("-q > out"); err == nil {
		t.Fatal("shell metacharacter should refuse the split")
	}

	table, err := parseTOMLTable("minversion = \"7.0\"\npython_files = [\"check_*.py\"]\ntestpaths = [\n  \"tests\",\n]\naddopts = [\"-q\", \"--tb=short\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	got, err := settingsFromMap(table)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.pythonFiles, []string{"check_*.py"}) {
		t.Fatalf("toml files %#v", got.pythonFiles)
	}
	if !reflect.DeepEqual(got.testPaths, []string{"tests"}) {
		t.Fatalf("toml paths %#v", got.testPaths)
	}
	if !reflect.DeepEqual(got.addopts, []string{"-q", "--tb=short"}) {
		t.Fatalf("toml addopts %#v", got.addopts)
	}
	if _, err := parseTOMLTable("addopts = {x = 1}\n"); err == nil {
		t.Fatal("inline table")
	}
	if _, err := parseTOMLTable("addopts = \"\"\"\n-q\n\"\"\"\n"); err == nil {
		t.Fatal("multiline quotes")
	}
}

func TestFlagTablesDisjoint(t *testing.T) {
	for name := range pytestBlock {
		if _, ok := pytestLong[name]; ok {
			t.Fatalf("%s is both a block flag and a kept flag", name)
		}
	}
}

func TestExpandIgnoresOtherPrograms(t *testing.T) {
	cmd := model.Command{Name: "g", Argv: []string{"go", "test", "./..."}, Cwd: "."}
	assertUnchanged(t, t.TempDir(), cmd)
}
