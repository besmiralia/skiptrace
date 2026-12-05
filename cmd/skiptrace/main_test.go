package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/besmiralia/skiptrace/internal/engine"
)

func TestFormatResultLineJavaSelection(t *testing.T) {
	cases := []struct {
		it   *engine.CommandResult
		want string
	}{
		{
			it:   &engine.CommandResult{Name: "java/gson", Skipped: true, Reason: "tests_matched", TestsRan: 0, TestsTotal: 40},
			want: "SKIP java/gson (tests_matched) tests=0/40",
		},
		{
			it:   &engine.CommandResult{Name: "java/gson", Passed: true, TestsRan: 2, TestsTotal: 40},
			want: "PASS java/gson tests=2/40",
		},
		{
			it:   &engine.CommandResult{Name: "java/gson", ExitCode: 1, TestsRan: 2, TestsTotal: 40},
			want: "FAIL java/gson (exit 1) tests=2/40",
		},
		{
			it:   &engine.CommandResult{Name: "unit", Skipped: true, Reason: "matched"},
			want: "SKIP unit (matched)",
		},
		{
			it:   &engine.CommandResult{Name: "unit", Passed: true},
			want: "PASS unit",
		},
		{
			it:   &engine.CommandResult{Name: "unit", ExitCode: 2},
			want: "FAIL unit (exit 2)",
		},
	}
	for _, tc := range cases {
		if got := formatResultLine(tc.it); got != tc.want {
			t.Fatalf("got %q want %q", got, tc.want)
		}
	}
}

func TestVersionLineUsesReleaseStamp(t *testing.T) {
	prevVersion, prevCommit := version, commit
	t.Cleanup(func() {
		version, commit = prevVersion, prevCommit
	})

	version, commit = "dev", ""
	if got := versionLine(); got != "skiptrace dev" {
		t.Fatalf("source build: %q", got)
	}
	version, commit = "v1.0.0", "0123456789abcdef"
	if got := versionLine(); got != "skiptrace v1.0.0 (0123456789abcdef)" {
		t.Fatalf("release build: %q", got)
	}
}

func TestObserverFlagHelpOmitsFake(t *testing.T) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	var observer string
	fs.StringVar(&observer, "observer", "", observerFlagUsage)
	usage := fs.Lookup("observer").Usage
	if strings.Contains(strings.ToLower(usage), "fake") {
		t.Fatalf("production help advertises fake: %q", usage)
	}
	for _, want := range []string{"auto", "strace", "fanotify-helper"} {
		if !strings.Contains(usage, want) {
			t.Fatalf("help %q missing %s", usage, want)
		}
	}
}

func TestGitHubSummaryCountsAndTotal(t *testing.T) {
	res := &engine.RunResult{
		TotalMS: 10000,
		Items: []*engine.CommandResult{
			{Name: "kept", Skipped: true, DurationMS: 99999},
			{Name: "api", DurationMS: 3000},
			{Name: "web", DurationMS: 4000},
		},
	}
	got := githubSummary(res)
	want := "\n### skiptrace\n\nSkipped 1. Ran 2. Total 10s (skiptrace 3s + tests 7s).\n"
	if got != want {
		t.Fatalf("summary:\n got %q\nwant %q", got, want)
	}
}

func TestGitHubSummaryUsesTestsWhenTheyExceedTheClock(t *testing.T) {
	got := githubSummary(&engine.RunResult{
		TotalMS: 10,
		Items:   []*engine.CommandResult{{Name: "slow", DurationMS: 50}},
	})
	want := "\n### skiptrace\n\nSkipped 0. Ran 1. Total 50ms (skiptrace 0ms + tests 50ms).\n"
	if got != want {
		t.Fatalf("summary:\n got %q\nwant %q", got, want)
	}
}

func TestWriteGitHubSummaryAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "summary.md")
	if err := os.WriteFile(path, []byte("existing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_STEP_SUMMARY", path)
	writeGitHubSummary(&engine.RunResult{
		TotalMS: 1500,
		Items: []*engine.CommandResult{
			{Skipped: true},
			{DurationMS: 1000},
		},
	})
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if !strings.HasPrefix(got, "existing\n") {
		t.Fatalf("summary replaced existing text: %q", got)
	}
	want := "existing\n\n### skiptrace\n\nSkipped 1. Ran 1. Total 1.5s (skiptrace 500ms + tests 1s).\n"
	if got != want {
		t.Fatalf("summary:\n got %q\nwant %q", got, want)
	}
}

func TestWriteGitHubSummaryCreatesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", path)
	writeGitHubSummary(&engine.RunResult{
		TotalMS: 10,
		Items:   []*engine.CommandResult{{Skipped: true}},
	})
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "\n### skiptrace\n\nSkipped 1. Ran 0. Total 10ms (skiptrace 10ms + tests 0ms).\n"
	if string(b) != want {
		t.Fatalf("summary:\n got %q\nwant %q", b, want)
	}
}

func TestWriteGitHubSummarySkipsWhenUnset(t *testing.T) {
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	writeGitHubSummary(&engine.RunResult{TotalMS: 5, Items: []*engine.CommandResult{{DurationMS: 5}}})
	writeGitHubSummary(nil)
}

func TestCmdRunAppendsJobSummary(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "skiptrace.json")
	if err := os.WriteFile(cfg, []byte(`{"version":1,"tests":"tests.json","store":{"path":".skiptrace/store"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tests.json"), []byte(`{"commands":[{"name":"ok","argv":["true"],"cwd":"."}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	summary := filepath.Join(dir, "summary.md")
	if err := os.WriteFile(summary, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_STEP_SUMMARY", summary)
	if code := cmdRun([]string{"--repo", dir, "--config", cfg, "--no-overhead-budget"}); code != 0 {
		t.Fatalf("exit %d", code)
	}
	b, err := os.ReadFile(summary)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if !strings.Contains(got, "Skipped 0. Ran 1.") {
		t.Fatalf("summary %q", got)
	}
	if !strings.Contains(got, "skiptrace ") || !strings.Contains(got, "+ tests ") {
		t.Fatalf("summary %q", got)
	}
}
