package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/besmiralia/skiptrace/internal/engine"
)

// Jest discovery runs jest --listTests and jest --showConfig before the
// tests. That work is part of preparation, and the default overhead ratio is
// smaller than one Jest startup, which would revoke the skip this test checks.
func TestJestSelectsFilesInOneProcess(t *testing.T) {
	requireStrace(t)
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skipf("npm install jest@29: %v", err)
	}
	root := t.TempDir()
	writeJestProject(t, root)
	cmd := exec.Command("npm", "install", "--silent", "--no-fund", "--no-audit", "jest@29")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("npm install jest@29: %v\n%s", err, out)
	}
	jestBin := filepath.Join(root, "node_modules", ".bin", "jest")
	if _, err := os.Stat(jestBin); err != nil {
		t.Skipf("npm install jest@29: %v", err)
	}
	t.Chdir(root)

	t.Run("file inputs", func(t *testing.T) {
		writeRepoFile(t, root, "tests.json", `{
  "commands": [
    {"name": "web", "argv": ["npm", "test"], "cwd": "."}
  ]
}
`)
		rec := runJest(t, root, "record")
		got := decisions(rec)
		if len(got) != 2 || got["web/test/a.test.js"] || got["web/test/b.test.js"] {
			t.Fatalf("record: %+v", rec.Items)
		}
		for _, it := range rec.Items {
			if !it.Passed || !it.Recorded {
				t.Fatalf("record item: %+v", it)
			}
		}
		marker, err := os.ReadFile(filepath.Join(root, "user-setup-marker.txt"))
		if err != nil || string(marker) != "skiptrace-user-setup\n" {
			t.Fatalf("user setupFilesAfterEnv did not run: %v %q", err, marker)
		}
		same := runJest(t, root, "run")
		got = decisions(same)
		if !got["web/test/a.test.js"] || !got["web/test/b.test.js"] {
			t.Fatalf("unchanged: %+v", same.Items)
		}
		writeRepoFile(t, root, "src/only-a.js", "module.exports = { n: 1 };\n// edited\n")
		edited := runJest(t, root, "run")
		byName := map[string]*engine.CommandResult{}
		for _, it := range edited.Items {
			byName[it.Name] = it
		}
		if a := byName["web/test/a.test.js"]; a == nil || a.Skipped || !a.Passed {
			t.Fatalf("importing test: %+v", a)
		}
		if b := byName["web/test/b.test.js"]; b == nil || !b.Skipped {
			t.Fatalf("other test: %+v", b)
		}
	})

	t.Run("coverage stays whole", func(t *testing.T) {
		writeRepoFile(t, root, "tests.json", `{
  "commands": [
    {"name": "web", "argv": ["`+filepath.ToSlash(jestBin)+`", "--coverage"], "cwd": "."}
  ]
}
`)
		// A separate store so the file-level records from the other case are
		// not this command's records. The parent name is the result name.
		writeRepoFile(t, root, "skiptrace.json", jestConfig("store-coverage"))
		res := runJest(t, root, "run")
		if len(res.Items) != 1 || res.Items[0].Name != "web" || res.Items[0].Skipped || !res.Items[0].Passed {
			t.Fatalf("coverage: %+v", res.Items)
		}
	})
}

func writeJestProject(t *testing.T, root string) {
	t.Helper()
	writeRepoFile(t, root, "package.json", `{
  "name": "jest-select-fixture",
  "private": true,
  "scripts": {"test": "jest"},
  "jest": {"testEnvironment": "node", "setupFilesAfterEnv": ["<rootDir>/user-setup.js"]}
}
`)
	writeRepoFile(t, root, "user-setup.js", `const fs = require("fs");
const path = require("path");
fs.writeFileSync(path.join(__dirname, "user-setup-marker.txt"), "skiptrace-user-setup\n");
`)
	writeRepoFile(t, root, "src/only-a.js", "module.exports = { n: 1 };\n")
	writeRepoFile(t, root, "test/a.test.js", `const lib = require("../src/only-a.js");
test("a", () => {
  expect(lib.n).toBe(1);
});
`)
	writeRepoFile(t, root, "test/b.test.js", `test("b", () => {
  expect(1).toBe(1);
});
`)
	writeRepoFile(t, root, "skiptrace.json", jestConfig(".skiptrace/store"))
}

func jestConfig(store string) string {
	return `{
  "version": 1,
  "tests": "tests.json",
  "store": {"path": "` + store + `"},
  "observer": {"kind": "strace"},
  "overhead": {"max_prepare": "5m", "max_ratio": 100}
}
`
}

func runJest(t *testing.T, root, mode string) *engine.RunResult {
	t.Helper()
	res, err := engine.Run(t.Context(), engine.Options{
		ConfigPath:       filepath.Join(root, "skiptrace.json"),
		RepoRoot:         root,
		Observer:         "strace",
		Mode:             mode,
		NoOverheadBudget: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range res.Items {
		if it.Passed || it.Skipped {
			continue
		}
		t.Logf("item %+v", it)
	}
	return res
}
