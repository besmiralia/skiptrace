package javaselect

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/besmiralia/skiptrace/internal/model"
)

func TestMethodHashesBodiesAndFailures(t *testing.T) {
	src := []byte("package demo;\nclass A {\n  void a() { return 1; }\n  void b() { return 1; }\n}\n")
	got, ok := MethodHashes(src)
	if !ok {
		t.Fatal("expected a confident parse")
	}
	if got["a"] == "" || got["b"] == "" {
		t.Fatalf("keys: %#v", got)
	}
	if got["a"] == got["b"] {
		t.Fatal("identical bodies of different methods may hash equal; bodies are equal here so hashes match only if the signature is excluded")
	}
	// Same signature text and same body: the span includes the signature, so
	// void a and void b differ. A second parse is stable.
	again, ok := MethodHashes(src)
	if !ok || again["a"] != got["a"] {
		t.Fatalf("unstable hash")
	}

	priv := []byte("class A { private void a() { return 1; } }")
	pub := []byte("class A { public void a() { return 1; } }")
	hp, ok1 := MethodHashes(priv)
	hu, ok2 := MethodHashes(pub)
	if !ok1 || !ok2 {
		t.Fatal("modifier parse")
	}
	if hp["a"] != hu["a"] {
		t.Fatal("modifiers sit outside the method span and must not change the hash")
	}

	changed := []byte("class A { private void a() { return 2; } }")
	hc, ok := MethodHashes(changed)
	if !ok || hc["a"] == hp["a"] {
		t.Fatal("body edit must change the hash")
	}

	bracesInString := []byte("class A { void a() { String s = \"}\"; } }")
	if _, ok := MethodHashes(bracesInString); !ok {
		t.Fatal("brace inside a string")
	}
	bracesInComment := []byte("class A { void a() { /* } */ return 1; } }")
	if _, ok := MethodHashes(bracesInComment); !ok {
		t.Fatal("brace inside a comment")
	}
	generic := []byte("class A { java.util.List<java.util.List<String>> a(java.util.Map<String, Integer> m) { return null; } }")
	if _, ok := MethodHashes(generic); !ok {
		t.Fatal("nested generics")
	}
	ctors := []byte("class A { A() { int x = 1; } static { int y = 2; } { int z = 3; } void m() {} }")
	keys, ok := MethodHashes(ctors)
	if !ok {
		t.Fatal("constructor and initializers")
	}
	for _, k := range []string{"<init>", "<clinit>", "<iinit>", "m"} {
		if keys[k] == "" {
			t.Fatalf("missing %s in %#v", k, keys)
		}
	}
	more := []string{
		"package com.example;\nimport org.junit.jupiter.api.Test;\npublic class FooTest {\n  @Test\n  void testAdd() { int n = 1 + 1; }\n}\n",
		"class A { public void m(String... xs) { } }",
		"class A { <T> T id(T t) { return t; } }",
		"class A { void m() { Runnable r = () -> { int x = 1; }; } }",
		"enum E { A, B; int n() { return 1; } }",
		"record R(int x) { int y() { return x; } }",
		"class A { @Anno(value = 1) private static final int f = 1; void m() {} }",
	}
	for _, s := range more {
		if _, ok := MethodHashes([]byte(s)); !ok {
			t.Fatalf("not confident:\n%s", s)
		}
	}
	if _, ok := MethodHashes([]byte("class A { void a() { }")); ok {
		t.Fatal("unbalanced braces must not be confident")
	}
	if _, ok := MethodHashes([]byte("class A { void a() { String s = \"oops; } }")); ok {
		t.Fatal("unterminated string")
	}
}

func TestRewriteMaven(t *testing.T) {
	tests := []TestID{
		{Class: "com.foo.BTest", Method: "testZ"},
		{Class: "com.foo.ATest", Method: "testB"},
		{Class: "com.foo.ATest", Method: "testA"},
		{Class: "com.foo.ATest", Method: "testA"},
	}
	in := []string{"mvn", "-B", "-q", "-f", "pom.xml", "test"}
	got, ok := RewriteMaven(in, tests)
	if !ok {
		t.Fatal("expected a maven test command")
	}
	want := []string{"mvn", "-B", "-q", "-f", "pom.xml", "-Dtest=com.foo.ATest#testA+testB,com.foo.BTest#testZ", "test"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	if !reflect.DeepEqual(in, []string{"mvn", "-B", "-q", "-f", "pom.xml", "test"}) {
		t.Fatal("argv was mutated")
	}

	whole, ok := RewriteMaven([]string{"mvnw", "verify", "test"}, []TestID{
		{Class: "com.foo.ATest", Method: ""},
		{Class: "com.foo.BTest", Method: "only"},
	})
	if !ok {
		t.Fatal("mvnw")
	}
	if whole[len(whole)-2] != "-Dtest=com.foo.ATest,com.foo.BTest#only" {
		t.Fatalf("class-only form: %q", whole)
	}

	cases := [][]string{
		{"gradle", "test"},
		{"mvn", "verify"},
		{"mvn", "test-compile"},
		{"mvn", "-Dtest=Foo", "test"},
		{"mvn", "-Dfailsafe.includes=Bar", "test"},
		{"mvn", "-Dfailsafe=Bar", "test"},
		{"mvn", "--also-make", "package"},
	}
	for _, argv := range cases {
		if _, ok := RewriteMaven(argv, []TestID{{Class: "a.B", Method: "m"}}); ok {
			t.Fatalf("rewrote %q", argv)
		}
	}
	if _, ok := RewriteMaven([]string{"mvn", "test"}, nil); ok {
		t.Fatal("empty selection")
	}
}

func TestSliceSentinelsFailClosed(t *testing.T) {
	root := t.TempDir()
	start := filepath.Join(root, ".skiptrace", "probe", "demo.ATest__testA.start")
	end := filepath.Join(root, ".skiptrace", "probe", "demo.ATest__testA.end")
	other := filepath.Join(root, ".skiptrace", "probe", "demo.ATest__testB.start")
	if deps, fail := Slice(root, nil); !fail || deps != nil {
		t.Fatalf("zero sentinels: fail=%v deps=%v", fail, deps)
	}
	ev := func(path string) model.Event { return model.Event{Kind: "open", Path: path, PID: 3} }
	if _, fail := Slice(root, []model.Event{ev(start)}); !fail {
		t.Fatal("unclosed window")
	}
	if _, fail := Slice(root, []model.Event{ev(end)}); !fail {
		t.Fatal("end without start")
	}
	if _, fail := Slice(root, []model.Event{ev(start), ev(other)}); !fail {
		t.Fatal("overlap")
	}
	if _, fail := Slice(root, []model.Event{
		ev(start),
		ev(filepath.Join(root, ".skiptrace", "probe", "demo.ATest__testB.end")),
	}); !fail {
		t.Fatal("mismatched end")
	}
	bad := filepath.Join(root, ".skiptrace", "probe", "not a sentinel.start")
	if _, fail := Slice(root, []model.Event{ev(bad)}); !fail {
		t.Fatal("malformed sentinel")
	}
	// Non-open events are not sentinels.
	if _, fail := Slice(root, []model.Event{{Kind: "access", Path: start}}); !fail {
		t.Fatal("access is not an open sentinel")
	}
	deps, fail := Slice(root, []model.Event{ev(start), ev(end)})
	if fail {
		t.Fatal("empty window should record the test")
	}
	id := TestID{Class: "demo.ATest", Method: "testA"}
	if _, ok := deps[id]; !ok {
		t.Fatalf("missing test: %#v", deps)
	}
}

func TestSliceMapsSourcesAndResources(t *testing.T) {
	javac := requireJavac(t)
	root := t.TempDir()
	sample := sampleSource
	writeFile(t, root, "src/main/java/demo/Sample.java", sample)
	writeFile(t, root, "src/main/java/demo/Other.java", otherSource)
	writeFile(t, root, "src/main/java/demo/Calls.java", callsSource)
	writeFile(t, root, "src/main/java/demo/Reflect.java", reflectSource)
	writeFile(t, root, "src/main/java/demo/Lam.java", lamSource)
	writeFile(t, root, "src/test/resources/fixture.json", "{\"a\":1}\n")
	writeFile(t, root, "lib/local.jar", "not-a-real-jar")
	compileJava(t, javac, root, []string{
		"src/main/java/demo/Sample.java",
		"src/main/java/demo/Other.java",
		"src/main/java/demo/Calls.java",
		"src/main/java/demo/Reflect.java",
		"src/main/java/demo/Lam.java",
	})

	sampleClass := filepath.Join(root, "target", "classes", "demo", "Sample.class")
	otherClass := filepath.Join(root, "target", "classes", "demo", "Other.class")
	callsClass := filepath.Join(root, "target", "classes", "demo", "Calls.class")
	reflectClass := filepath.Join(root, "target", "classes", "demo", "Reflect.class")
	lamClass := filepath.Join(root, "target", "classes", "demo", "Lam.class")
	outside := filepath.Join(t.TempDir(), "junit.jar")
	if err := os.WriteFile(outside, []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}

	probe := func(name, ext string) string {
		return filepath.Join(root, ".skiptrace", "probe", name+ext)
	}
	open := func(p string) model.Event { return model.Event{Kind: "open", Path: p} }
	events := []model.Event{
		open(filepath.Join(root, "src/main/java/demo/Sample.java")),
		open(filepath.Join(root, "src/main/java/demo/Other.java")),
		open(probe("demo.UsesTest__testA", ".start")),
		open(sampleClass),
		open(filepath.Join(root, "src/test/resources/fixture.json")),
		open(filepath.Join(root, "lib/local.jar")),
		open(outside),
		open(probe("demo.UsesTest__testA", ".end")),
		open(probe("demo.IgnoresTest__testB", ".start")),
		open(otherClass),
		open(probe("demo.IgnoresTest__testB", ".end")),
		open(probe("demo.CallsTest__testC", ".start")),
		open(callsClass),
		open(sampleClass),
		open(probe("demo.CallsTest__testC", ".end")),
		open(probe("demo.ReflectTest__testD", ".start")),
		open(reflectClass),
		open(sampleClass),
		open(probe("demo.ReflectTest__testD", ".end")),
		open(probe("demo.LamTest__testE", ".start")),
		open(lamClass),
		open(probe("demo.LamTest__testE", ".end")),
	}
	deps, fail := Slice(root, events)
	if fail {
		t.Fatal("slice failed closed")
	}
	uses := TestID{Class: "demo.UsesTest", Method: "testA"}
	ignores := TestID{Class: "demo.IgnoresTest", Method: "testB"}
	calls := TestID{Class: "demo.CallsTest", Method: "testC"}
	refl := TestID{Class: "demo.ReflectTest", Method: "testD"}
	lam := TestID{Class: "demo.LamTest", Method: "testE"}

	if !containsAll(deps[uses].Sources, "src/main/java/demo/Sample.java", "src/test/resources/fixture.json", "lib/local.jar") {
		t.Fatalf("uses sources: %#v", deps[uses].Sources)
	}
	for _, s := range deps[uses].Sources {
		if strings.HasSuffix(s, ".class") || strings.Contains(s, "junit") || strings.Contains(s, "Other.java") {
			t.Fatalf("uses recorded %s", s)
		}
	}
	if !containsAll(deps[ignores].Sources, "src/main/java/demo/Other.java") {
		t.Fatalf("ignores sources: %#v", deps[ignores].Sources)
	}
	if len(deps[ignores].Sources) != 1 {
		t.Fatalf("ignores should only map Other.java: %#v", deps[ignores].Sources)
	}
	if deps[uses].Reflective || deps[calls].Reflective || deps[lam].Reflective {
		t.Fatalf("unexpected reflective: uses=%v calls=%v lam=%v", deps[uses].Reflective, deps[calls].Reflective, deps[lam].Reflective)
	}
	if !deps[refl].Reflective {
		t.Fatal("reflection class should mark the test reflective")
	}
	if !hasRef(deps[uses].Methods, "demo/Sample", "used") {
		t.Fatalf("missing ref to used: %#v", deps[uses].Methods)
	}
	if hasRef(deps[uses].Methods, "demo/Sample", "unused") {
		t.Fatal("unused private method must not be a constant-pool ref")
	}
	if !hasRef(deps[calls].Methods, "demo/Sample", "util") {
		t.Fatal("Calls should reference Sample.util")
	}
	if hasRef(deps[uses].Methods, "demo/Sample", "util") {
		t.Fatal("Sample does not reference its own unused static method")
	}
	if deps[uses].MethodFlags["demo.Sample.used"]&accPrivate == 0 {
		t.Fatalf("used flags: %#v", deps[uses].MethodFlags)
	}
	if deps[uses].MethodFlags["demo.Sample.util"]&accStatic == 0 {
		t.Fatalf("util flags: %#v", deps[uses].MethodFlags)
	}
	if fineGrained(deps[uses].MethodFlags["demo.Sample.entry"]) {
		t.Fatalf("entry should be a public instance method: %04x", deps[uses].MethodFlags["demo.Sample.entry"])
	}

	// Gradle layout: build/classes/java/main/... maps the same source.
	gradleClass := filepath.Join(root, "build", "classes", "java", "main", "demo", "Sample.class")
	copyFile(t, sampleClass, gradleClass)
	gdeps, fail := Slice(root, []model.Event{
		open(probe("demo.UsesTest__testA", ".start")),
		open(gradleClass),
		open(probe("demo.UsesTest__testA", ".end")),
	})
	if fail {
		t.Fatal("gradle layout failed closed")
	}
	if !containsAll(gdeps[uses].Sources, "src/main/java/demo/Sample.java") {
		t.Fatalf("gradle sources: %#v", gdeps[uses].Sources)
	}

	// A SourceFile attribute that names a different file does not drop the mapping.
	patched := patchUTF8(t, mustRead(t, sampleClass), "Sample.java", "Simple.java")
	patchedPath := filepath.Join(root, "target", "classes", "demo", "Sample.class")
	// Keep the original for later tests by patching a copy under test-classes.
	patchedPath = filepath.Join(root, "target", "test-classes", "demo", "Sample.class")
	if err := os.MkdirAll(filepath.Dir(patchedPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(patchedPath, patched, 0o644); err != nil {
		t.Fatal(err)
	}
	pdeps, fail := Slice(root, []model.Event{
		open(probe("demo.UsesTest__testA", ".start")),
		open(patchedPath),
		open(probe("demo.UsesTest__testA", ".end")),
	})
	if fail {
		t.Fatal("source file mismatch must not fail the mapping")
	}
	if !containsAll(pdeps[uses].Sources, "src/main/java/demo/Sample.java") {
		t.Fatalf("patched sources: %#v", pdeps[uses].Sources)
	}

	// Unparseable project class fails closed.
	bogus := filepath.Join(root, "target", "classes", "demo", "Other.class")
	if err := os.WriteFile(bogus, []byte("not a class"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, fail := Slice(root, []model.Event{
		open(probe("demo.IgnoresTest__testB", ".start")),
		open(bogus),
		open(probe("demo.IgnoresTest__testB", ".end")),
	}); !fail {
		t.Fatal("unparseable project class")
	}
	// Restore Other.class for the selection tests below.
	compileJava(t, javac, root, []string{"src/main/java/demo/Other.java"})

	if err := AttachSources(root, deps); err != nil {
		t.Fatal(err)
	}
	if deps[uses].SourceMethods["demo.Sample.used"] == "" || deps[uses].Digests["src/test/resources/fixture.json"] == "" {
		t.Fatalf("attach did not record hashes: %#v", deps[uses])
	}
	if deps[uses].Shape["src/main/java/demo/Sample.java"] == "" {
		t.Fatal("missing shape")
	}

	now := func(rel string) (string, error) {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:]), nil
	}
	if dec := Decide(root, deps, now); dec.All || len(dec.Tests) != 0 {
		t.Fatalf("unchanged tree selected %#v", dec)
	}

	restore := snapshot(t, root, "src/main/java/demo/Sample.java", "src/main/java/demo/Other.java", "src/test/resources/fixture.json", "lib/local.jar")
	t.Cleanup(restore)

	// Private method that is referenced.
	writeFile(t, root, "src/main/java/demo/Sample.java", strings.Replace(sample, "n++;", "n += 2;", 1))
	dec := Decide(root, deps, now)
	assertTests(t, dec, uses, calls, refl)
	restore()

	// Private method that nothing references. Only the reflective test reruns.
	writeFile(t, root, "src/main/java/demo/Sample.java", strings.Replace(sample, "n--;", "n -= 3;", 1))
	dec = Decide(root, deps, now)
	assertTests(t, dec, refl)
	restore()

	// Public static method: only a constant-pool ref, plus reflection.
	writeFile(t, root, "src/main/java/demo/Sample.java", strings.Replace(sample, "return 1;", "return 4;", 1))
	dec = Decide(root, deps, now)
	assertTests(t, dec, calls, refl)
	restore()

	// Public instance method selects every test that opened the class.
	writeFile(t, root, "src/main/java/demo/Sample.java", strings.Replace(sample, "used();", "used(); used();", 1))
	dec = Decide(root, deps, now)
	assertTests(t, dec, uses, calls, refl)
	restore()

	// Field edit selects every test that lists the file.
	writeFile(t, root, "src/main/java/demo/Sample.java", strings.Replace(sample, "int n = 1;", "int n = 9;", 1))
	dec = Decide(root, deps, now)
	assertTests(t, dec, uses, calls, refl)
	restore()

	// Resource and in-repo jar.
	writeFile(t, root, "src/test/resources/fixture.json", "{\"a\":2}\n")
	dec = Decide(root, deps, now)
	assertTests(t, dec, uses)
	restore()
	writeFile(t, root, "lib/local.jar", "changed")
	dec = Decide(root, deps, now)
	assertTests(t, dec, uses)
	restore()

	// Deleted dependency selects the tests that listed it.
	if err := os.Remove(filepath.Join(root, "src/test/resources/fixture.json")); err != nil {
		t.Fatal(err)
	}
	dec = Decide(root, deps, now)
	assertTests(t, dec, uses)
	restore()

	// Every recorded test selected -> All.
	// Touch every Java file those tests depend on via one shared edit each.
	writeFile(t, root, "src/main/java/demo/Sample.java", strings.Replace(sample, "int n = 1;", "int n = 3;", 1))
	writeFile(t, root, "src/main/java/demo/Other.java", strings.Replace(otherSource, "return 1;", "return 8;", 1))
	writeFile(t, root, "src/main/java/demo/Lam.java", strings.Replace(lamSource, "r.run();", "r.run(); r.run();", 1))
	dec = Decide(root, deps, now)
	// Lam's edit selects LamTest. Other selects Ignores. Sample's field selects
	// Uses, Calls, Reflect. That is every recorded test.
	if !dec.All || len(dec.Tests) != 0 {
		t.Fatalf("expected All, got %#v", dec)
	}
	restore()

	// Unparsed source selects every test that lists the file once the bytes change.
	badSrc := []byte("class {")
	writeFile(t, root, "src/main/java/demo/Broken.java", "class Broken { void ok() {} }\n")
	one := map[TestID]Deps{
		{Class: "demo.B", Method: "t"}: {Sources: []string{"src/main/java/demo/Broken.java"}},
	}
	if err := AttachSources(root, one); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "src/main/java/demo/Broken.java", string(badSrc))
	// The file no longer parses. The only recorded test is selected, so the
	// decision is All and the caller runs the original argv.
	dec = Decide(root, one, now)
	if !dec.All || len(dec.Tests) != 0 {
		t.Fatalf("unparsed edit: %#v", dec)
	}
	// A fresh attach of the broken file reports the failure.
	broken := map[TestID]Deps{
		{Class: "demo.B", Method: "t"}: {Sources: []string{"src/main/java/demo/Broken.java"}},
	}
	if err := AttachSources(root, broken); err == nil || !broken[TestID{Class: "demo.B", Method: "t"}].Unparsed {
		t.Fatalf("err=%v unparsed=%v", err, broken[TestID{Class: "demo.B", Method: "t"}].Unparsed)
	}
}

func TestParseConstantPoolDirect(t *testing.T) {
	javac := requireJavac(t)
	root := t.TempDir()
	writeFile(t, root, "demo/Sample.java", sampleSource)
	writeFile(t, root, "demo/Other.java", otherSource)
	cmd := exec.Command(javac, "-d", root, filepath.Join(root, "demo", "Sample.java"), filepath.Join(root, "demo", "Other.java"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("javac: %v\n%s", err, out)
	}
	refs, flags, reflective, err := ParseConstantPool(mustRead(t, filepath.Join(root, "demo", "Sample.class")))
	if err != nil {
		t.Fatal(err)
	}
	if reflective {
		t.Fatal("Sample is not reflective")
	}
	if !hasRef(refs, "demo/Sample", "used") || hasRef(refs, "demo/Sample", "unused") {
		t.Fatalf("refs: %#v", refs)
	}
	if flags["demo.Sample.used"]&accPrivate == 0 || flags["demo.Sample.unused"]&accPrivate == 0 {
		t.Fatalf("flags: %#v", flags)
	}
	if _, _, _, err := ParseConstantPool([]byte{0, 1, 2}); err == nil {
		t.Fatal("expected an error on a truncated file")
	}
}

func TestStructuralEditsAndMissingFlags(t *testing.T) {
	root := t.TempDir()
	src := "package demo;\npublic class C {\n  static { int x = 1; }\n  private void hidden() {}\n}\n"
	writeFile(t, root, "src/main/java/demo/C.java", src)
	dSrc := "package demo;\npublic class D { void m() {} }\n"
	writeFile(t, root, "src/main/java/demo/D.java", dSrc)
	methods, ok := bindMethods("src/main/java/demo/C.java", []byte(src))
	if !ok {
		t.Fatal("parse C")
	}
	shape, ok := sourceShape([]byte(src))
	if !ok {
		t.Fatal("shape C")
	}
	sum := sha256.Sum256([]byte(src))
	digest := hex.EncodeToString(sum[:])
	c := Deps{
		Sources:       []string{"src/main/java/demo/C.java"},
		SourceMethods: methods,
		Digests:       map[string]string{"src/main/java/demo/C.java": digest},
		Shape:         map[string]string{"src/main/java/demo/C.java": shape},
		MethodFlags: map[string]uint16{
			"demo.C.<clinit>": accStatic,
			"demo.C.hidden":   accPrivate,
		},
		Methods: []MethodRef{{Owner: "demo/C", Name: "hidden", Desc: "()V"}},
	}
	dMethods, ok := bindMethods("src/main/java/demo/D.java", []byte(dSrc))
	if !ok {
		t.Fatal("parse D")
	}
	dShape, ok := sourceShape([]byte(dSrc))
	if !ok {
		t.Fatal("shape D")
	}
	dSum := sha256.Sum256([]byte(dSrc))
	other := Deps{
		Sources:       []string{"src/main/java/demo/D.java"},
		SourceMethods: dMethods,
		Digests:       map[string]string{"src/main/java/demo/D.java": hex.EncodeToString(dSum[:])},
		Shape:         map[string]string{"src/main/java/demo/D.java": dShape},
	}
	lister := TestID{Class: "demo.L", Method: "t"}
	otherID := TestID{Class: "demo.O", Method: "t"}
	recorded := map[TestID]Deps{lister: c, otherID: other}
	now := func(rel string) (string, error) {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return "", err
		}
		s := sha256.Sum256(b)
		return hex.EncodeToString(s[:]), nil
	}
	writeFile(t, root, "src/main/java/demo/C.java", strings.Replace(src, "int x = 1;", "int x = 2;", 1))
	dec := Decide(root, recorded, now)
	assertTests(t, dec, lister)

	// No flags for the private method: every test that lists the file.
	c.MethodFlags = map[string]uint16{}
	recorded[lister] = c
	writeFile(t, root, "src/main/java/demo/C.java", strings.Replace(src, "hidden() {}", "hidden() { int z = 1; }", 1))
	dec = Decide(root, recorded, now)
	assertTests(t, dec, lister)
}

func TestIgnoredBuildDirsAndOutsideJar(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "target/foo.json", "{}\n")
	writeFile(t, root, "build/foo.json", "{}\n")
	writeFile(t, root, "src/foo.json", "{}\n")
	outside := filepath.Join(t.TempDir(), "lib.jar")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	start := filepath.Join(root, ".skiptrace", "probe", "a.B__m.start")
	end := filepath.Join(root, ".skiptrace", "probe", "a.B__m.end")
	deps, fail := Slice(root, []model.Event{
		{Kind: "open", Path: start},
		{Kind: "open", Path: filepath.Join(root, "target", "foo.json")},
		{Kind: "open", Path: filepath.Join(root, "build", "foo.json")},
		{Kind: "open", Path: filepath.Join(root, "src", "foo.json")},
		{Kind: "open", Path: outside},
		{Kind: "open", Path: end},
	})
	if fail {
		t.Fatal("failed closed")
	}
	got := deps[TestID{Class: "a.B", Method: "m"}].Sources
	if !reflect.DeepEqual(got, []string{"src/foo.json"}) {
		t.Fatalf("sources: %#v", got)
	}
}

func TestOpenBeforeStartIsNotADependency(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "src/main/java/demo/Only.java", "package demo;\npublic class Only { void m() {} }\n")
	writeFile(t, root, "src/test/resources/early.json", "{}\n")
	probe := filepath.Join(root, ".skiptrace", "probe")
	events := []model.Event{
		{Kind: "open", Path: filepath.Join(root, "src/main/java/demo/Only.java")},
		{Kind: "open", Path: filepath.Join(root, "src/test/resources/early.json")},
		{Kind: "open", Path: filepath.Join(probe, "demo.T__m.start")},
		{Kind: "open", Path: filepath.Join(root, "README.md")},
		{Kind: "open", Path: filepath.Join(probe, "demo.T__m.end")},
	}
	writeFile(t, root, "README.md", "hi\n")
	deps, fail := Slice(root, events)
	if fail {
		t.Fatal(fail)
	}
	id := TestID{Class: "demo.T", Method: "m"}
	if !reflect.DeepEqual(deps[id].Sources, []string{"README.md"}) {
		t.Fatalf("sources: %#v", deps[id].Sources)
	}
}

func requireJavac(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac is missing")
	}
	return p
}

func compileJava(t *testing.T, javac, root string, rels []string) {
	t.Helper()
	args := []string{"-d", filepath.Join(root, "target", "classes")}
	for _, rel := range rels {
		args = append(args, filepath.Join(root, filepath.FromSlash(rel)))
	}
	cmd := exec.Command(javac, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("javac: %v\n%s", err, out)
	}
}

func writeFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, mustRead(t, src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func patchUTF8(t *testing.T, class []byte, from, to string) []byte {
	t.Helper()
	if len(from) != len(to) {
		t.Fatalf("patch length %q %q", from, to)
	}
	if !bytes.Contains(class, []byte(from)) {
		t.Fatalf("class file has no %q", from)
	}
	return bytes.Replace(class, []byte(from), []byte(to), 1)
}

func containsAll(got []string, want ...string) bool {
	set := map[string]bool{}
	for _, g := range got {
		set[g] = true
	}
	for _, w := range want {
		if !set[w] {
			return false
		}
	}
	return true
}

func hasRef(refs []MethodRef, owner, name string) bool {
	for _, r := range refs {
		if r.Owner == owner && r.Name == name {
			return true
		}
	}
	return false
}

func assertTests(t *testing.T, dec Decision, want ...TestID) {
	t.Helper()
	sortIDs(want)
	if dec.All {
		t.Fatalf("All set, want %v", want)
	}
	got := append([]TestID(nil), dec.Tests...)
	sortIDs(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v want %#v", got, want)
	}
}

func sortIDs(ids []TestID) {
	// Decision.Tests is already sorted. Keep this local for the want slice.
	for i := 1; i < len(ids); i++ {
		j := i
		for j > 0 && (ids[j].Class < ids[j-1].Class || (ids[j].Class == ids[j-1].Class && ids[j].Method < ids[j-1].Method)) {
			ids[j], ids[j-1] = ids[j-1], ids[j]
			j--
		}
	}
}

func snapshot(t *testing.T, root string, rels ...string) func() {
	t.Helper()
	type saved struct {
		rel  string
		body []byte
	}
	var files []saved
	for _, rel := range rels {
		files = append(files, saved{rel: rel, body: mustRead(t, filepath.Join(root, filepath.FromSlash(rel)))})
	}
	return func() {
		for _, f := range files {
			writeFile(t, root, f.rel, string(f.body))
		}
	}
}

const sampleSource = `package demo;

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

    public static int util() {
        return 1;
    }
}
`

const otherSource = `package demo;

public class Other {
    public int value() {
        return 1;
    }
}
`

const callsSource = `package demo;

public class Calls {
    public int go() {
        return Sample.util();
    }
}
`

const reflectSource = `package demo;

import java.lang.reflect.Method;

public class Reflect {
    public void poke(Class<?> c) throws Exception {
        Method m = c.getDeclaredMethod("unused");
        m.setAccessible(true);
    }
}
`

const lamSource = `package demo;

public class Lam {
    public void entry() {
        Runnable r = () -> {};
        r.run();
    }
}
`
