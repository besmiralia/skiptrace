package golang

import (
	"reflect"
	"testing"
)

func TestParseTestSplitsFlagsAndPatterns(t *testing.T) {
	got, ok := ParseTest([]string{"go", "test", "-race", "-count=1", "-tags", "integration", "./...", "-args", "-update"})
	if !ok {
		t.Fatal("expected a go test command")
	}
	if !got.HasCount || got.Block || got.SawArgs != true {
		t.Fatalf("flags: %+v", got)
	}
	if !reflect.DeepEqual(got.Patterns, []string{"./..."}) {
		t.Fatalf("patterns: %q", got.Patterns)
	}
	if !reflect.DeepEqual(got.BuildFlags, []string{"-race", "-tags", "integration"}) {
		t.Fatalf("build flags: %#v", got.BuildFlags)
	}
	if !reflect.DeepEqual(got.Flags, []string{"-race", "-count=1", "-tags", "integration"}) {
		t.Fatalf("flags: %#v", got.Flags)
	}
	if !reflect.DeepEqual(got.BinaryArgs, []string{"-update"}) {
		t.Fatalf("binary args: %#v", got.BinaryArgs)
	}
}

func TestParseTestKeepsSinglePackage(t *testing.T) {
	got, ok := ParseTest([]string{"go", "test", "./pkg"})
	if !ok {
		t.Fatal("expected a go test command")
	}
	if multiPackage(got.Patterns) {
		t.Fatalf("single path should stay one package: %#v", got.Patterns)
	}
	_, ok = ParseTest([]string{"go", "test", "-C", "sub", "./..."})
	if ok {
		t.Fatal("-C after the verb is not a go test form this splitter accepts")
	}
	got, ok = ParseTest([]string{"go", "-C", "services", "test", "./..."})
	if !ok || !reflect.DeepEqual(got.Leading, []string{"-C", "services"}) {
		t.Fatalf("leading -C: ok=%v leading=%#v", ok, got.Leading)
	}
}

func TestParseTestRefusesUnknownAndFileLists(t *testing.T) {
	if _, ok := ParseTest([]string{"python3", "-m", "pytest"}); ok {
		t.Fatal("pytest is not go test")
	}
	if _, ok := ParseTest([]string{"go", "test", "-not-a-real-flag", "./..."}); ok {
		t.Fatal("unknown flag must refuse the split")
	}
	if _, ok := ParseTest([]string{"go", "test", "a_test.go"}); ok {
		t.Fatal("a file list is one package and is not split")
	}
	got, ok := ParseTest([]string{"go", "test", "-c", "-o", "out.test", "./..."})
	if !ok || !got.Block {
		t.Fatalf("compile-only should be recognized and blocked: ok=%v %+v", ok, got)
	}
}

func TestMultiPackage(t *testing.T) {
	if !multiPackage([]string{"./..."}) {
		t.Fatal("./... matches many packages")
	}
	if !multiPackage([]string{"./a", "./b"}) {
		t.Fatal("two paths can be two packages")
	}
	if multiPackage([]string{"./pkg"}) || multiPackage(nil) {
		t.Fatal("one path or local directory mode is one package")
	}
}
