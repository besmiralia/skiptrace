package java

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/java/select"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/record"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

func TestMavenTestArgv(t *testing.T) {
	yes := [][]string{
		{"mvn", "test"},
		{"mvnw", "surefire:test"},
		{"/usr/bin/mvn", "-B", "-f", "pom.xml", "test"},
		{"./mvnw", "test"},
		{"mvnw.cmd", "surefire:test"},
	}
	for _, argv := range yes {
		if !isMavenTestCommand(argv) {
			t.Fatalf("expected maven test: %q", argv)
		}
	}
	no := [][]string{
		{"gradle", "test"},
		{"gradlew", "test"},
		{"mvn", "verify"},
		{"mvn", "test-compile"},
		{"mvn", "package"},
		{"maven", "test"},
		{"mvn"},
		{"true"},
	}
	for _, argv := range no {
		if isMavenTestCommand(argv) {
			t.Fatalf("not a maven test command: %q", argv)
		}
	}
	s := javaStrategy{}
	if s.Applies([]string{"mvn", "test"}) {
		t.Fatal("maven test stays one command; Expand does not claim it")
	}
	if !s.Owns("", model.Command{Argv: []string{"mvn", "test"}, Cwd: "."}) {
		t.Fatal("maven test is the java trace selector")
	}
	if s.Owns("", model.Command{Argv: []string{"gradle", "test"}, Cwd: "."}) {
		t.Fatal("gradle test is expanded by project")
	}
}

func TestDropPerTestSourcesKeepsCommandInputs(t *testing.T) {
	inputs := []model.Input{
		{Kind: "dir", Path: "repo:src/main/java/demo", Value: "sha256:dir"},
		{Kind: "file", Path: "repo:notes.txt", Value: "sha256:notes"},
		{Kind: "file", Path: "repo:pom.xml", Value: "sha256:pom"},
		{Kind: "file", Path: "repo:src/main/java/demo/Other.java", Value: "sha256:other"},
		{Kind: "file", Path: "repo:src/main/java/demo/Sample.java", Value: "sha256:sample"},
		{Kind: "file", Path: "repo:src/test/resources/fixture.json", Value: "sha256:fix"},
		{Kind: "fingerprint", Path: "go-toolchain", Value: "sha256:go"},
	}
	deps := map[javaselect.TestID]javaselect.Deps{
		{Class: "demo.UsesTest", Method: "testA"}: {Sources: []string{
			"src/main/java/demo/Sample.java",
			"pom.xml",
			"src/test/resources/fixture.json",
		}},
	}
	got := dropPerTestSources(inputs, deps)
	want := map[string]bool{
		"dir repo:src/main/java/demo":             true,
		"file repo:notes.txt":                     true,
		"file repo:pom.xml":                       true,
		"file repo:src/main/java/demo/Other.java": true,
		"fingerprint go-toolchain":                true,
	}
	if len(got) != len(want) {
		t.Fatalf("kept %#v", got)
	}
	for _, in := range got {
		if !want[in.Kind+" "+in.Path] {
			t.Fatalf("unexpected input %s %s", in.Kind, in.Path)
		}
	}
}

func TestSourceEditIsNotACommandMismatch(t *testing.T) {
	dir := t.TempDir()
	sample := filepath.Join(dir, "src", "main", "java", "demo", "Sample.java")
	pom := filepath.Join(dir, "pom.xml")
	if err := os.MkdirAll(filepath.Dir(sample), 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte("package demo;\npublic class Sample {\n  private void used() { int n = 1; }\n}\n")
	if err := os.WriteFile(sample, body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pom, []byte("<project/>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	b := record.NewBuilder(dir, cfg)
	b.Observer = "fake"
	b.AddEvents(
		model.Event{Kind: "open", Path: pom},
		model.Event{Kind: "open", Path: sample},
	)
	rec, err := b.Build(model.Command{Name: "java/gson", Argv: []string{"mvn", "test"}, Cwd: "."}, nil, 0, time.Millisecond, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	rec.Inputs = dropPerTestSources(rec.Inputs, map[javaselect.TestID]javaselect.Deps{
		{Class: "demo.T", Method: "m"}: {Sources: []string{"src/main/java/demo/Sample.java"}},
	})
	for _, in := range rec.Inputs {
		if in.Kind == "file" && in.Path == "repo:src/main/java/demo/Sample.java" {
			t.Fatal("per-test source stayed a command input")
		}
	}
	edited := []byte("package demo;\npublic class Sample {\n  private void used() { int n = 2; }\n}\n")
	if err := os.WriteFile(sample, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := record.FirstMismatch(dir, cfg, rec.Inputs)
	if err != nil {
		t.Fatal(err)
	}
	if m != nil {
		t.Fatalf("source edit looked like a command mismatch: %+v", m)
	}
	newFile := filepath.Join(dir, "src", "main", "java", "demo", "New.java")
	if err := os.WriteFile(newFile, []byte("package demo;\npublic class New {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err = record.FirstMismatch(dir, cfg, rec.Inputs)
	if err != nil {
		t.Fatal(err)
	}
	if m == nil || m.Kind != "dir" {
		t.Fatalf("new file should change a directory listing, got %+v", m)
	}
}

func TestFileNowHexAndMissing(t *testing.T) {
	dir := t.TempDir()
	rel := "src/A.java"
	abs := filepath.Join(dir, "src", "A.java")
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte("class A {}\n")
	if err := os.WriteFile(abs, body, 0o644); err != nil {
		t.Fatal(err)
	}
	now := fileNow(dir)
	got, err := now(rel)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	if got != hex.EncodeToString(sum[:]) {
		t.Fatalf("digest %s", got)
	}
	if err := os.Remove(abs); err != nil {
		t.Fatal(err)
	}
	if _, err := now(rel); err == nil {
		t.Fatal("gone file should be an error so Decide selects tests that list it")
	}
}

func TestFilteredRunKeepsInputsTheSubsetDidNotOpen(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range []string{"src/test/resources/a.json", "src/test/resources/b.json", "pom.xml"} {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(rel+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	prevDeps := map[javaselect.TestID]javaselect.Deps{
		{Class: "a.A", Method: "testA"}: {Sources: []string{"src/test/resources/a.json"}},
		{Class: "a.B", Method: "testB"}: {Sources: []string{"src/test/resources/b.json"}},
	}
	raw, err := json.Marshal(prevDeps)
	if err != nil {
		t.Fatal(err)
	}
	jar := "/home/dev/.m2/repository/demo/only-b/1.0/only-b.jar"
	prev := &model.Record{
		JavaTests: raw,
		Inputs: []model.Input{
			{Kind: "file", Path: "repo:pom.xml", Value: "sha256:old"},
			{Kind: "file", Path: jar, Value: "sha256:jar"},
		},
	}
	probe := filepath.Join(dir, ".skiptrace", "probe")
	events := []model.Event{
		{Kind: "open", Path: filepath.Join(dir, "pom.xml")},
		{Kind: "open", Path: filepath.Join(probe, "a.A__testA.start")},
		{Kind: "open", Path: filepath.Join(dir, "src", "test", "resources", "a.json")},
		{Kind: "open", Path: filepath.Join(probe, "a.A__testA.end")},
	}
	rec := &model.Record{Inputs: []model.Input{
		{Kind: "file", Path: "repo:pom.xml", Value: "sha256:new"},
	}}
	if !(javaStrategy{}).Finish(strategy.FinishInput{
		RepoRoot: dir, Rec: rec, Events: events,
		Executed: []string{"mvn", "-Dtest=a.A#testA", "test"},
		Original: []string{"mvn", "test"}, Prev: prev,
	}) {
		t.Fatal("filtered trace with a closed window should be stored")
	}
	deps := map[javaselect.TestID]javaselect.Deps{}
	if err := json.Unmarshal(rec.JavaTests, &deps); err != nil {
		t.Fatal(err)
	}
	if _, ok := deps[javaselect.TestID{Class: "a.B", Method: "testB"}]; !ok {
		t.Fatalf("skipped test was dropped: %#v", deps)
	}
	if !inputIs(rec.Inputs, "file", jar, "sha256:jar") {
		t.Fatalf("jar opened only by the skipped test was lost: %#v", rec.Inputs)
	}
	if !inputIs(rec.Inputs, "file", "repo:pom.xml", "sha256:new") {
		t.Fatalf("pom hash was not taken from this run: %#v", rec.Inputs)
	}
}

func TestFilteredRunWithoutSentinelsIsNotStored(t *testing.T) {
	rec := &model.Record{Inputs: []model.Input{{Kind: "file", Path: "repo:pom.xml", Value: "sha256:pom"}}}
	prev := &model.Record{JavaTests: []byte(`{"a.A#testA":{}}`)}
	kept := append([]model.Input(nil), rec.Inputs...)
	if (javaStrategy{}).Finish(strategy.FinishInput{
		RepoRoot: t.TempDir(), Rec: rec, Events: []model.Event{{Kind: "open", Path: "pom.xml"}},
		Executed: []string{"mvn", "-Dtest=a.A#testA", "test"},
		Original: []string{"mvn", "test"}, Prev: prev,
	}) {
		t.Fatal("a rewritten trace with no test windows should not replace the stored record")
	}
	if len(rec.JavaTests) != 0 {
		t.Fatalf("rejected trace stored java tests: %s", rec.JavaTests)
	}
	if len(rec.Inputs) != len(kept) || rec.Inputs[0] != kept[0] {
		t.Fatalf("rejected trace changed inputs: %#v", rec.Inputs)
	}
	full := &model.Record{Inputs: kept}
	if !(javaStrategy{}).Finish(strategy.FinishInput{
		RepoRoot: t.TempDir(), Rec: full, Events: []model.Event{{Kind: "open", Path: "pom.xml"}},
		Executed: []string{"mvn", "test"}, Original: []string{"mvn", "test"},
	}) {
		t.Fatal("a full run with no windows is still a command-level record")
	}
	if len(full.JavaTests) != 0 {
		t.Fatal("full run without windows should not invent per-test deps")
	}
}

func inputIs(inputs []model.Input, kind, path, value string) bool {
	for _, in := range inputs {
		if in.Kind == kind && in.Path == path && in.Value == value {
			return true
		}
	}
	return false
}
