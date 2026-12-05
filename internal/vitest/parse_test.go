package vitest

import (
	"strings"
	"testing"
)

func TestParseFlags(t *testing.T) {
	two := []string{"a.test.js", "b.test.js"}
	cases := []struct {
		name  string
		args  []string
		block bool
		run   bool
		files []string
	}{
		{name: "coverage", args: []string{"run", "--coverage"}, block: true},
		{name: "coverage equals", args: []string{"run", "--coverage=false"}, block: true},
		{name: "coverage dotted", args: []string{"run", "--coverage.provider", "v8"}, block: true},
		{name: "watch flag", args: []string{"run", "--watch"}, block: true},
		{name: "watch short", args: []string{"run", "-w"}, block: true},
		{name: "watch command", args: []string{"watch", "a.test.js"}, block: true},
		{name: "dev is watch", args: []string{"dev"}, block: true},
		{name: "shard", args: []string{"run", "--shard", "1/2"}, block: true},
		{name: "since last run", args: []string{"--run", "--since-last-run"}, block: true},
		{name: "project", args: []string{"run", "--project", "web"}, block: true},
		{name: "workspace", args: []string{"run", "--workspace", "vitest.workspace.ts"}, block: true},
		{name: "browser", args: []string{"run", "--browser"}, block: true},
		{name: "ui", args: []string{"run", "--ui"}, block: true},
		{name: "typecheck", args: []string{"run", "--typecheck"}, block: true},
		{name: "related", args: []string{"related", "src/a.js"}, block: true},
		{name: "changed", args: []string{"run", "--changed"}, block: true},
		{name: "bare vitest", args: nil, run: false},
		{name: "two files", args: append([]string{"run"}, two...), run: true, files: two},
		{name: "run flag", args: append([]string{"--run"}, two...), run: true, files: two},
		{name: "unknown flag", args: []string{"run", "--not-a-real-flag", "a.test.js"}, block: true},
		{name: "unknown equals", args: append([]string{"run", "--not-a-real-flag=1"}, two...), run: true, files: two},
		{name: "end of flags", args: []string{"run", "--", "a.test.js"}, block: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseVitestArgs(tc.args)
			if got.block != tc.block {
				t.Fatalf("block=%v, want %v", got.block, tc.block)
			}
			if tc.block {
				return
			}
			if got.run != tc.run {
				t.Fatalf("run=%v, want %v", got.run, tc.run)
			}
			if strings.Join(got.positionals, ",") != strings.Join(tc.files, ",") {
				t.Fatalf("files=%v, want %v", got.positionals, tc.files)
			}
		})
	}
}

func TestParseKeepsConfigAndDoesNotCopyReporter(t *testing.T) {
	got := parseVitestArgs([]string{
		"run", "--config", "vitest.config.ts", "--reporter", "json",
		"--dir", "web", "a.test.js", "b.test.js",
	})
	if got.block || !got.run {
		t.Fatalf("parsed: %+v", got)
	}
	if !got.hasConfig || got.config != "vitest.config.ts" {
		t.Fatalf("config: %+v", got)
	}
	if len(got.reporters) != 1 || got.reporters[0] != "json" {
		t.Fatalf("reporters: %v", got.reporters)
	}
	if strings.Join(got.positionals, ",") != "a.test.js,b.test.js" {
		t.Fatalf("files: %v", got.positionals)
	}
	if strings.Join(got.flags, " ") != "--dir web" {
		t.Fatalf("flags: %v", got.flags)
	}
	for _, flag := range got.flags {
		if strings.Contains(flag, "reporter") || strings.Contains(flag, "config") {
			t.Fatalf("rewritten flag was copied: %v", got.flags)
		}
	}
}

func TestParseListOutput(t *testing.T) {
	cwd := t.TempDir()
	got, ok := parseListOutput(cwd, "", "b.test.js\na.test.js\na.test.js\n")
	if !ok || strings.Join(got, ",") != "a.test.js,b.test.js" {
		t.Fatalf("list: %v ok=%v", got, ok)
	}
	if _, ok := parseListOutput(cwd, "", "a.test.js\n../outside.test.js\n"); ok {
		t.Fatal("parent path must stay whole")
	}
	if _, ok := parseListOutput(cwd, "", "[web] a.test.js\n"); ok {
		t.Fatal("project prefix must stay whole")
	}
	if _, ok := parseListOutput(cwd, "", ""); ok {
		t.Fatal("empty list")
	}
}
