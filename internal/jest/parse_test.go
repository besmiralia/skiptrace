package jest

import (
	"reflect"
	"testing"
)

func TestParseBlocksUnsafeModes(t *testing.T) {
	cases := [][]string{
		{"--coverage"},
		{"--collectCoverage"},
		{"--watch"},
		{"--watchAll"},
		{"--onlyChanged"},
		{"-o"},
		{"--shard", "1/2"},
		{"--shard=1/2"},
		{"--changedSince", "main"},
		{"--findRelatedTests"},
		{"--lastCommit"},
		{"--onlyFailures"},
		{"-f"},
		{"--testPathPattern", "foo"},
		{"--testNamePattern", "name"},
		{"-t", "name"},
		{"--no-coverage"},
	}
	for _, args := range cases {
		got, ok := parseJestArgs(args)
		if !ok || !got.block {
			t.Fatalf("parse(%v) ok=%v block=%v", args, ok, got.block)
		}
	}
}

func TestParseCopiesSafeFlagsAndKeepsPositionals(t *testing.T) {
	got, ok := parseJestArgs([]string{"--ci", "--runInBand", "--maxWorkers", "2", "test/a.test.js"})
	if !ok || got.block {
		t.Fatalf("ok=%v block=%v", ok, got.block)
	}
	if !reflect.DeepEqual(got.positionals, []string{"test/a.test.js"}) {
		t.Fatalf("positionals: %#v", got.positionals)
	}
	want := []string{"--ci", "--runInBand", "--maxWorkers", "2"}
	if !reflect.DeepEqual(got.copy, want) {
		t.Fatalf("copy:\n got %#v\nwant %#v", got.copy, want)
	}
}

func TestParseUnknownFlag(t *testing.T) {
	if _, ok := parseJestArgs([]string{"--not-a-jest-flag"}); ok {
		t.Fatal("a bare unknown flag might consume the next token")
	}
	if _, ok := parseJestArgs([]string{"--maxWorkers"}); ok {
		t.Fatal("missing option value")
	}
	got, ok := parseJestArgs([]string{"--not-a-jest-flag=1", "test/a.test.js"})
	if !ok || got.block {
		t.Fatalf("attached unknown value: ok=%v block=%v", ok, got.block)
	}
	if !reflect.DeepEqual(got.positionals, []string{"test/a.test.js"}) {
		t.Fatalf("positionals: %#v", got.positionals)
	}
	if !reflect.DeepEqual(got.copy, []string{"--not-a-jest-flag=1"}) {
		t.Fatalf("copy: %#v", got.copy)
	}
}

func TestParseJSONIsNotCopiedAsANormalFlag(t *testing.T) {
	got, ok := parseJestArgs([]string{"--json", "--outputFile", "out.json", "--ci"})
	if !ok || got.block || !got.sawJSON || !got.sawOutput {
		t.Fatalf("%+v ok=%v", got, ok)
	}
	if !reflect.DeepEqual(got.copy, []string{"--ci"}) {
		t.Fatalf("copy: %#v", got.copy)
	}
	if !reflect.DeepEqual(got.jsonFlags, []string{"--json", "--outputFile", "out.json"}) {
		t.Fatalf("json flags: %#v", got.jsonFlags)
	}
}
