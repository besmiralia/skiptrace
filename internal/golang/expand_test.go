package golang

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

func testModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/split\n\ngo 1.22\n")
	writeFile(t, filepath.Join(root, "a", "a.go"), "package a\n\nfunc A() int { return 1 }\n")
	writeFile(t, filepath.Join(root, "a", "a_test.go"), "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tif A() != 1 {\n\t\tt.Fatal()\n\t}\n}\n")
	writeFile(t, filepath.Join(root, "b", "b.go"), "package b\n\nfunc B() int { return 2 }\n")
	writeFile(t, filepath.Join(root, "b", "b_test.go"), "package b\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {\n\tif B() != 2 {\n\t\tt.Fatal()\n\t}\n}\n")
	writeFile(t, filepath.Join(root, "lib", "lib.go"), "package lib\n\nfunc L() int { return 3 }\n")
	writeFile(t, filepath.Join(root, "tagged", "t.go"), "package tagged\n\nfunc T() int { return 4 }\n")
	writeFile(t, filepath.Join(root, "tagged", "t_test.go"), "//go:build integration\n\npackage tagged\n\nimport \"testing\"\n\nfunc TestT(t *testing.T) {\n\tif T() != 4 {\n\t\tt.Fatal()\n\t}\n}\n")
	return root
}

func TestExpandSplitsPackagesWithTests(t *testing.T) {
	root := testModule(t)
	got, err := Expand(context.Background(), root, model.Command{
		Name: "go",
		Argv: []string{"go", "test", "-race", "./..."},
		Cwd:  ".",
		Lang: []string{"go"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []model.Command{
		{Name: "go/a", Argv: []string{"go", "test", "-race", "-count=1", "./a"}, Cwd: ".", Lang: []string{"go"}},
		{Name: "go/b", Argv: []string{"go", "test", "-race", "-count=1", "./b"}, Cwd: ".", Lang: []string{"go"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expanded:\n got %#v\nwant %#v", got, want)
	}
}

func TestExpandLeavesASinglePackageAlone(t *testing.T) {
	root := testModule(t)
	cmd := model.Command{Name: "go/a", Argv: []string{"go", "test", "./a"}, Cwd: "."}
	got, err := Expand(context.Background(), root, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], cmd) {
		t.Fatalf("single package changed: %#v", got)
	}
}

func TestExpandTwoExplicitPackages(t *testing.T) {
	root := testModule(t)
	got, err := Expand(context.Background(), root, model.Command{
		Name: "go",
		Argv: []string{"go", "test", "-count", "1", "./b", "./a"},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d commands: %#v", len(got), got)
	}
	if got[0].Name != "go/a" || got[1].Name != "go/b" {
		t.Fatalf("names: %s %s", got[0].Name, got[1].Name)
	}
	wantA := []string{"go", "test", "-count", "1", "./a"}
	if !reflect.DeepEqual(got[0].Argv, wantA) {
		t.Fatalf("argv: %#v", got[0].Argv)
	}
}

func TestExpandHonorsBuildTags(t *testing.T) {
	root := testModule(t)
	plain, err := Expand(context.Background(), root, model.Command{
		Name: "go",
		Argv: []string{"go", "test", "./..."},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, cmd := range plain {
		if cmd.Name == "go/tagged" {
			t.Fatal("integration tests must stay out without -tags")
		}
	}
	tagged, err := Expand(context.Background(), root, model.Command{
		Name: "go",
		Argv: []string{"go", "test", "-tags=integration", "./..."},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, cmd := range tagged {
		names = append(names, cmd.Name)
	}
	want := []string{"go/a", "go/b", "go/tagged"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("names: %v", names)
	}
}

func TestExpandWorkspaceModules(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.work"), "go 1.22\n\nuse ./moda\nuse ./modb\n")
	writeFile(t, filepath.Join(root, "moda", "go.mod"), "module example.com/moda\n\ngo 1.22\n")
	writeFile(t, filepath.Join(root, "moda", "a.go"), "package moda\n\nfunc A() int { return 1 }\n")
	writeFile(t, filepath.Join(root, "moda", "a_test.go"), "package moda\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tif A() != 1 {\n\t\tt.Fatal()\n\t}\n}\n")
	writeFile(t, filepath.Join(root, "modb", "go.mod"), "module example.com/modb\n\ngo 1.22\n")
	writeFile(t, filepath.Join(root, "modb", "b.go"), "package modb\n\nfunc B() int { return 2 }\n")
	writeFile(t, filepath.Join(root, "modb", "b_test.go"), "package modb\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {\n\tif B() != 2 {\n\t\tt.Fatal()\n\t}\n}\n")
	got, err := Expand(context.Background(), root, model.Command{
		Name: "go",
		Argv: []string{"go", "test", "./..."},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "go/moda" || got[1].Name != "go/modb" {
		t.Fatalf("workspace split: %#v", got)
	}
}

func TestExpandWorkspaceOnePackageStillRewrites(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.work"), "go 1.22\n\nuse ./moda\n")
	writeFile(t, filepath.Join(root, "moda", "go.mod"), "module example.com/moda\n\ngo 1.22\n")
	writeFile(t, filepath.Join(root, "moda", "a.go"), "package moda\n\nfunc A() int { return 1 }\n")
	writeFile(t, filepath.Join(root, "moda", "a_test.go"), "package moda\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tif A() != 1 {\n\t\tt.Fatal()\n\t}\n}\n")
	got, err := Expand(context.Background(), root, model.Command{
		Name: "go",
		Argv: []string{"go", "test", "./..."},
		Cwd:  ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"go", "test", "-count=1", "./moda"}
	if len(got) != 1 || got[0].Name != "go/moda" || !reflect.DeepEqual(got[0].Argv, want) {
		t.Fatalf("workspace rewrite: %#v", got)
	}
}

func TestExpandListFailureKeepsTheCommand(t *testing.T) {
	root := t.TempDir()
	cmd := model.Command{Name: "go", Argv: []string{"go", "test", "./..."}, Cwd: "."}
	got, err := Expand(context.Background(), root, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], cmd) {
		t.Fatalf("list failure changed the command: %#v", got)
	}
}

func TestExpandSkipsOtherPrograms(t *testing.T) {
	cmd := model.Command{Name: "py", Argv: []string{"python3", "-m", "pytest", "tests"}, Cwd: "."}
	got, err := Expand(context.Background(), t.TempDir(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], cmd) {
		t.Fatalf("non-go command changed: %#v", got)
	}
}
