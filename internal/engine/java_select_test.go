//go:build skiptrace_fake

package engine_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/engine"
	"github.com/besmiralia/skiptrace/internal/java/agent"
	"github.com/besmiralia/skiptrace/internal/java/select"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/observe"
	"github.com/besmiralia/skiptrace/internal/record"
	"github.com/besmiralia/skiptrace/internal/store"
)

const sampleJava = `package demo;

public class Sample {
    private int n = 1;

    public void entry() {
        used();
    }

    private void used() {
        n++;
    }

    private void unused() {
        n--;
    }
}
`

const otherJava = `package demo;

public class Other {
    public int value() {
        return 1;
    }
}
`

func TestMavenSelectionRewritesSkipsAndLeavesOtherCommands(t *testing.T) {
	if _, err := exec.LookPath("javac"); err != nil {
		t.Skip("javac is missing")
	}
	if _, err := exec.LookPath("jar"); err != nil {
		t.Skip("jar is missing")
	}
	observe.ClearFakeScripts()
	t.Cleanup(observe.ClearFakeScripts)

	root := t.TempDir()
	parentTool := os.Getenv("JAVA_TOOL_OPTIONS")
	t.Cleanup(func() {
		if got := os.Getenv("JAVA_TOOL_OPTIONS"); got != parentTool {
			t.Errorf("JAVA_TOOL_OPTIONS changed in the parent: %q", got)
		}
	})

	sampleRel := "src/main/java/demo/Sample.java"
	otherRel := "src/main/java/demo/Other.java"
	writeRel(t, root, sampleRel, sampleJava)
	writeRel(t, root, otherRel, otherJava)
	writeRel(t, root, "pom.xml", "<project/>\n")
	writeRel(t, root, "notes.txt", "one\n")
	compileDemo(t, root)

	if _, err := agent.EnsureAgent(filepath.Join(root, ".skiptrace", "agent")); err != nil {
		t.Fatal(err)
	}

	mvn := filepath.Join(root, "bin", "mvn")
	gradle := filepath.Join(root, "bin", "gradle")
	mvnLog := filepath.Join(root, "mvn.log")
	gradleLog := filepath.Join(root, "gradle.log")
	// Create the logs first so a later command does not change the root listing
	// the Maven record already stored.
	writeRel(t, root, "mvn.log", "")
	writeRel(t, root, "gradle.log", "")
	writeLogScript(t, mvn, mvnLog)
	writeLogScript(t, gradle, gradleLog)

	mavenArgv := []string{mvn, "test"}
	otherArgv := []string{gradle, "test"}
	writeTests(t, root, []model.Command{
		{Name: "java/gson", Argv: mavenArgv, Cwd: "."},
		{Name: "other", Argv: otherArgv, Cwd: "."},
	})
	cfgPath := filepath.Join(root, "skiptrace.json")
	if err := os.WriteFile(cfgPath, []byte(`{
  "version": 1,
  "tests": "tests.json",
  "store": { "path": ".skiptrace/store" },
  "observer": { "kind": "fake" }
}`), 0o644); err != nil {
		t.Fatal(err)
	}

	sampleClass := filepath.Join(root, "target", "classes", "demo", "Sample.class")
	otherClass := filepath.Join(root, "target", "classes", "demo", "Other.class")
	probe := filepath.Join(root, ".skiptrace", "probe")
	open := func(p string) model.Event { return model.Event{Kind: "open", Path: p} }
	full := []model.Event{
		open(filepath.Join(root, "pom.xml")),
		open(filepath.Join(root, filepath.FromSlash(sampleRel))),
		open(filepath.Join(root, filepath.FromSlash(otherRel))),
		open(filepath.Join(probe, "demo.UsesTest__testA.start")),
		open(sampleClass),
		open(filepath.Join(probe, "demo.UsesTest__testA.end")),
		open(filepath.Join(probe, "demo.OtherTest__testB.start")),
		open(otherClass),
		open(filepath.Join(probe, "demo.OtherTest__testB.end")),
	}
	subset := []model.Event{
		open(filepath.Join(root, "pom.xml")),
		open(filepath.Join(root, filepath.FromSlash(sampleRel))),
		open(filepath.Join(root, filepath.FromSlash(otherRel))),
		open(filepath.Join(probe, "demo.UsesTest__testA.start")),
		open(sampleClass),
		open(filepath.Join(probe, "demo.UsesTest__testA.end")),
	}
	observe.SetFakeScript(mavenArgv, full)
	observe.SetFakeScript(otherArgv, []model.Event{open(filepath.Join(root, "notes.txt"))})
	rewritten := []string{mvn, "-Dtest=demo.UsesTest#testA", "test"}
	observe.SetFakeScript(rewritten, subset)

	opts := engine.Options{
		ConfigPath:       cfgPath,
		RepoRoot:         root,
		Observer:         "fake",
		NoOverheadBudget: true,
	}
	ctx := context.Background()
	opts.Mode = "record"
	recorded, err := engine.Run(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	gson := itemNamed(t, recorded, "java/gson")
	other := itemNamed(t, recorded, "other")
	if !gson.Passed || !gson.Recorded || !reflect.DeepEqual(gson.ExecutedArgv, mavenArgv) {
		t.Fatalf("record maven: %+v", gson)
	}
	if !other.Passed || !other.Recorded || !reflect.DeepEqual(other.ExecutedArgv, otherArgv) {
		t.Fatalf("record other: %+v", other)
	}
	if gson.TestsTotal != 0 || other.TestsTotal != 0 {
		t.Fatalf("record should not report selection: maven=%+v other=%+v", gson, other)
	}

	rec := newestPass(t, root, "java/gson")
	if !reflect.DeepEqual(rec.Key.Argv, mavenArgv) {
		t.Fatalf("stored argv %q", rec.Key.Argv)
	}
	deps := decodeTests(t, rec.JavaTests)
	if _, ok := deps[javaselect.TestID{Class: "demo.UsesTest", Method: "testA"}]; !ok {
		t.Fatalf("missing UsesTest: %#v", deps)
	}
	if _, ok := deps[javaselect.TestID{Class: "demo.OtherTest", Method: "testB"}]; !ok {
		t.Fatalf("missing OtherTest: %#v", deps)
	}
	for _, in := range rec.Inputs {
		if in.Kind == "file" && (strings.HasSuffix(in.Path, "Sample.java") || strings.HasSuffix(in.Path, "Other.java")) {
			t.Fatalf("per-test source stored as a command input: %+v", in)
		}
	}
	if !hasInput(rec, "file", "repo:pom.xml") || !hasKind(rec, "dir") {
		t.Fatalf("pom or directory listing missing: %#v", rec.Inputs)
	}
	if !strings.Contains(readLog(t, mvnLog), "-javaagent:") || !strings.Contains(readLog(t, mvnLog), filepath.Join(root, ".skiptrace", "probe")) {
		t.Fatalf("maven child did not get the agent:\n%s", readLog(t, mvnLog))
	}
	if strings.Contains(readLog(t, gradleLog), "javaagent") {
		t.Fatalf("non-maven command got the agent:\n%s", readLog(t, gradleLog))
	}

	// A private method body edit is not a command-level mismatch.
	writeRel(t, root, sampleRel, strings.Replace(sampleJava, "n++;", "n += 2;", 1))
	writeRel(t, root, "notes.txt", "two\n")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	mismatch, err := record.FirstMismatch(root, cfg, rec.Inputs)
	if err != nil {
		t.Fatal(err)
	}
	if mismatch != nil {
		t.Fatalf("source edit mismatched the command: %+v", mismatch)
	}

	opts.Mode = "run"
	selected, err := engine.Run(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	gson = itemNamed(t, selected, "java/gson")
	other = itemNamed(t, selected, "other")
	if gson.Skipped || !gson.Passed || !reflect.DeepEqual(gson.ExecutedArgv, rewritten) {
		t.Fatalf("filtered maven: %+v", gson)
	}
	if gson.TestsRan != 1 || gson.TestsTotal != 2 {
		t.Fatalf("filtered counts: %+v", gson)
	}
	joined := strings.Join(gson.ExecutedArgv, " ")
	if strings.Contains(joined, "OtherTest") {
		t.Fatalf("ran the other test: %q", joined)
	}
	if other.Skipped || !other.Passed || !reflect.DeepEqual(other.ExecutedArgv, otherArgv) || other.TestsTotal != 0 {
		t.Fatalf("non-maven command changed: %+v", other)
	}
	if strings.Contains(readLog(t, gradleLog), "-Dtest=") || strings.Contains(readLog(t, gradleLog), "javaagent") {
		t.Fatalf("gradle log:\n%s", readLog(t, gradleLog))
	}

	// The filtered run stores both tests, with the edited source's digest.
	after := newestPass(t, root, "java/gson")
	if len(decodeTests(t, after.JavaTests)) != 2 {
		t.Fatalf("subset run dropped a test: %s", after.JavaTests)
	}
	mvnLines := logLines(t, mvnLog)
	gradleLines := logLines(t, gradleLog)

	// Nothing else changed. Maven is not started. The other command skips on its own inputs.
	opts.Mode = "run"
	quiet, err := engine.Run(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	gson = itemNamed(t, quiet, "java/gson")
	other = itemNamed(t, quiet, "other")
	if !gson.Skipped || gson.Reason != "tests_matched" || gson.TestsRan != 0 || gson.TestsTotal != 2 || len(gson.ExecutedArgv) != 0 {
		t.Fatalf("expected a selection skip: %+v", gson)
	}
	if !other.Skipped || other.Reason != "matched" || other.TestsTotal != 0 || len(other.ExecutedArgv) != 0 {
		t.Fatalf("non-maven skip changed: %+v", other)
	}
	if got := logLines(t, mvnLog); got != mvnLines {
		t.Fatalf("maven was started on a selection skip: %d lines, was %d\n%s", got, mvnLines, readLog(t, mvnLog))
	}
	if got := logLines(t, gradleLog); got != gradleLines {
		t.Fatalf("non-maven command was started: %d lines, was %d", got, gradleLines)
	}
}

func writeRel(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeLogScript(t *testing.T, path, log string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// Quote with single quotes. The temp path has no quotes.
	body := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + log + "'\nprintf '%s\\n' \"$JAVA_TOOL_OPTIONS\" >> '" + log + "'\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeTests(t *testing.T, root string, commands []model.Command) {
	t.Helper()
	b, err := json.Marshal(struct {
		Commands []model.Command `json:"commands"`
	}{Commands: commands})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "tests.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func compileDemo(t *testing.T, root string) {
	t.Helper()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(javac, "-d", filepath.Join(root, "target", "classes"),
		filepath.Join(root, "src", "main", "java", "demo", "Sample.java"),
		filepath.Join(root, "src", "main", "java", "demo", "Other.java"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("javac: %v\n%s", err, out)
	}
}

func itemNamed(t *testing.T, res *engine.RunResult, name string) *engine.CommandResult {
	t.Helper()
	for _, it := range res.Items {
		if it.Name == name {
			return it
		}
	}
	t.Fatalf("missing %s in %+v", name, res.Items)
	return nil
}

func newestPass(t *testing.T, root, name string) *model.Record {
	t.Helper()
	st, err := store.OpenLocal(filepath.Join(root, ".skiptrace", "store"))
	if err != nil {
		t.Fatal(err)
	}
	all, err := st.ListAll()
	if err != nil {
		t.Fatal(err)
	}
	var best *model.Record
	for _, recs := range all {
		for _, r := range recs {
			if r.CommandName != name || r.Result.Status != "pass" || !r.Observer.Complete {
				continue
			}
			if best == nil || r.CreatedAt.After(best.CreatedAt) {
				best = r
			}
		}
	}
	if best == nil {
		t.Fatalf("no passing record for %s", name)
	}
	return best
}

func decodeTests(t *testing.T, raw json.RawMessage) map[javaselect.TestID]javaselect.Deps {
	t.Helper()
	var deps map[javaselect.TestID]javaselect.Deps
	if err := json.Unmarshal(raw, &deps); err != nil {
		t.Fatalf("java_tests: %v\n%s", err, raw)
	}
	return deps
}

func hasInput(rec *model.Record, kind, path string) bool {
	for _, in := range rec.Inputs {
		if in.Kind == kind && in.Path == path {
			return true
		}
	}
	return false
}

func hasKind(rec *model.Record, kind string) bool {
	for _, in := range rec.Inputs {
		if in.Kind == kind {
			return true
		}
	}
	return false
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func logLines(t *testing.T, path string) int {
	t.Helper()
	text := readLog(t, path)
	if text == "" {
		return 0
	}
	return strings.Count(text, "\n")
}
