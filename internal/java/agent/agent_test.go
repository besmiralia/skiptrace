package agent

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestToolOptionsQuotesSpaces(t *testing.T) {
	plain := ToolOptions("/opt/skiptrace-agent.jar", "/tmp/probe")
	if plain != "-javaagent:/opt/skiptrace-agent.jar=/tmp/probe" {
		t.Fatalf("plain options = %q", plain)
	}
	spaced := ToolOptions("/opt/my agent.jar", "/tmp/probe dir")
	want := `"-javaagent:/opt/my agent.jar=/tmp/probe dir"`
	if spaced != want {
		t.Fatalf("spaced options = %q, want %q", spaced, want)
	}
	single := quoteToolOption(`-javaagent:/opt/a"b.jar=/tmp/probe dir`)
	if single != `'-javaagent:/opt/a"b.jar=/tmp/probe dir'` {
		t.Fatalf("single-quoted options = %q", single)
	}
}

func TestEnsureAgentReusesJar(t *testing.T) {
	requireJavac(t)
	cache := filepath.Join(t.TempDir(), "agent cache")
	jar, err := EnsureAgent(cache)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(jar); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(jar, past, past); err != nil {
		t.Fatal(err)
	}
	again, err := EnsureAgent(cache)
	if err != nil {
		t.Fatal(err)
	}
	if again != jar {
		t.Fatalf("rebuilt jar path %s, want %s", again, jar)
	}
	st, err := os.Stat(jar)
	if err != nil {
		t.Fatal(err)
	}
	if !st.ModTime().Equal(past) {
		t.Fatalf("jar was rewritten, mtime %s", st.ModTime())
	}
}

func TestInserterAddsProbeReference(t *testing.T) {
	requireJavac(t)
	cache := t.TempDir()
	jar, err := EnsureAgent(cache)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "Sample.java")
	if err := os.WriteFile(src, []byte(sampleJava), 0o644); err != nil {
		t.Fatal(err)
	}
	javac(t, dir, src)
	inClass := filepath.Join(dir, "Sample.class")
	outClass := filepath.Join(dir, "Sample.out.class")
	original, err := os.ReadFile(inClass)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(original, []byte("io/skiptrace/Probe")) {
		t.Fatal("unmodified class already names the probe")
	}
	run(t, dir, nil, "java", "-cp", jar, "io.skiptrace.InsertMain", inClass, outClass, "run")
	edited, err := os.ReadFile(outClass)
	if err != nil {
		t.Fatal(err)
	}
	utf8, method := constantPoolProbe(edited)
	if !utf8 || !method {
		t.Fatalf("constant pool probe utf8=%v methodref=%v", utf8, method)
	}
	if err := os.WriteFile(inClass, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(dir, "probe")
	run(t, dir, nil, "java", "-Dio.skiptrace.probe="+probe, "-cp", dir+string(os.PathListSeparator)+jar, "Sample")
	assertSentinel(t, probe, "probe.start")
}

func TestRunNotifierSentinels(t *testing.T) {
	requireJavac(t)
	cache := filepath.Join(t.TempDir(), "agent cache")
	jar, err := EnsureAgent(cache)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(jar, " ") && !strings.Contains(ToolOptions(jar, "/tmp/x"), `"`) {
		t.Fatal("jar path with a space was not quoted")
	}

	dir := t.TempDir()
	writeJava(t, dir, "org/junit/runner/Description.java", fakeDescription)
	writeJava(t, dir, "org/junit/runner/notification/RunNotifier.java", fakeRunNotifier)
	writeJava(t, dir, "Drive.java", fakeDrive)
	javac(t, dir,
		filepath.Join(dir, "org/junit/runner/Description.java"),
		filepath.Join(dir, "org/junit/runner/notification/RunNotifier.java"),
		filepath.Join(dir, "Drive.java"),
	)

	probe := filepath.Join(dir, "probe dir")
	opts := ToolOptions(jar, probe)
	if !strings.HasPrefix(opts, `"`) || !strings.HasSuffix(opts, `"`) {
		t.Fatalf("JAVA_TOOL_OPTIONS = %q, want quotes around a path with spaces", opts)
	}
	runJavaAgent(t, dir, dir, opts, "Drive")
	assertSentinel(t, probe, "com.example.Foo__class.start")
	assertSentinel(t, probe, "com.example.Foo__class.end")
	assertSentinel(t, probe, "com.example.Baz__.start")
	assertSentinel(t, probe, "com.example.Baz__.end")
	assertSentinel(t, probe, "com.example.Bar__a_b_0_.start")
	assertSentinel(t, probe, "com.example.Bar__a_b_0_.end")
	if _, err := os.Stat(filepath.Join(probe, "com.example.Foo__null.start")); err == nil {
		t.Fatal("null method name was written as null")
	}

	if _, err := exec.LookPath("strace"); err != nil {
		t.Log("strace not installed; skipped openat check")
		return
	}
	trace := filepath.Join(dir, "trace.txt")
	cmd := exec.Command("strace", "-f", "-qq", "-e", "trace=file", "-o", trace,
		"java", "-cp", dir, "Drive")
	cmd.Dir = dir
	cmd.Env = envWith("JAVA_TOOL_OPTIONS=" + opts)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("strace java: %v\n%s", err, out)
	}
	body, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, name := range []string{"com.example.Foo__class.start", "com.example.Bar__a_b_0_.end"} {
		if !strings.Contains(text, name) {
			t.Fatalf("strace output has no %s\n%s", name, text)
		}
		if !strings.Contains(text, "openat(") && !strings.Contains(text, "open(") {
			t.Fatalf("strace output has no open for %s\n%s", name, text)
		}
	}
}

func TestJUnit4Program(t *testing.T) {
	requireJavac(t)
	jar, err := EnsureAgent(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	junit := junit4Jar(t)
	if junit == "" {
		t.Log("junit-4.13.2.jar unavailable; asserting sentinels through a fake RunNotifier")
		TestRunNotifierSentinels(t)
		return
	}
	dir := t.TempDir()
	writeJava(t, dir, "com/example/TinyTest.java", tinyJUnit4)
	javac(t, dir, "-cp", junit, filepath.Join(dir, "com/example/TinyTest.java"))
	probe := filepath.Join(dir, "probe")
	cp := dir + string(os.PathListSeparator) + junit
	runJavaAgent(t, dir, cp, ToolOptions(jar, probe), "com.example.TinyTest")
	assertSentinel(t, probe, "com.example.TinyTest__adds.start")
	assertSentinel(t, probe, "com.example.TinyTest__adds.end")
	assertSentinel(t, probe, "com.example.TinyTest__reads.start")
	assertSentinel(t, probe, "com.example.TinyTest__reads.end")
	if _, err := os.Stat(filepath.Join(probe, "com.example.TinyTest__class.start")); err == nil {
		t.Fatal("suite description was marked as a test method")
	}
}

func TestJUnitPlatformProgram(t *testing.T) {
	requireJavac(t)
	cpJars := platformClasspath(t)
	if cpJars == "" {
		t.Skip("JUnit Platform jars are not available")
	}
	jar, err := EnsureAgent(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeJava(t, dir, "com/example/Tiny5.java", tinyJUnit5)
	javac(t, dir, "-cp", cpJars, filepath.Join(dir, "com/example/Tiny5.java"))
	probe := filepath.Join(dir, "probe")
	cp := dir + string(os.PathListSeparator) + cpJars
	runJavaAgent(t, dir, cp, ToolOptions(jar, probe), "com.example.Tiny5")
	assertSentinel(t, probe, "com.example.Tiny5__adds.start")
	assertSentinel(t, probe, "com.example.Tiny5__adds.end")
	if _, err := os.Stat(filepath.Join(probe, "com.example.Tiny5__class.start")); err == nil {
		t.Fatal("class container was marked as a test method")
	}
}

func TestDefaultProbeDirectory(t *testing.T) {
	requireJavac(t)
	jar, err := EnsureAgent(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeJava(t, dir, "org/junit/runner/Description.java", fakeDescription)
	writeJava(t, dir, "org/junit/runner/notification/RunNotifier.java", fakeRunNotifier)
	writeJava(t, dir, "Drive.java", defaultDrive)
	javac(t, dir,
		filepath.Join(dir, "org/junit/runner/Description.java"),
		filepath.Join(dir, "org/junit/runner/notification/RunNotifier.java"),
		filepath.Join(dir, "Drive.java"),
	)
	// No '=' argument: the agent must fall back to .skiptrace/probe.
	run(t, dir, []string{"JAVA_TOOL_OPTIONS=-javaagent:" + jar}, "java", "-cp", dir, "Drive")
	assertSentinel(t, filepath.Join(dir, ".skiptrace", "probe"), "com.example.Foo__adds.start")
	assertSentinel(t, filepath.Join(dir, ".skiptrace", "probe"), "com.example.Foo__adds.end")
}

func requireJavac(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("javac"); err != nil {
		t.Skip("javac not found")
	}
}

func javac(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("javac", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("javac %v: %v\n%s", args, err, out)
	}
}

func writeJava(t *testing.T, dir, rel, body string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runJavaAgent(t *testing.T, dir, classpath, toolOptions, main string) {
	t.Helper()
	run(t, dir, []string{"JAVA_TOOL_OPTIONS=" + toolOptions}, "java", "-cp", classpath, main)
}

func run(t *testing.T, dir string, extra []string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = envWith(extra...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func envWith(extra ...string) []string {
	skip := map[string]bool{}
	for _, e := range extra {
		if i := strings.IndexByte(e, '='); i >= 0 {
			skip[e[:i]] = true
		}
	}
	// Drop tool options the parent process may have inherited.
	skip["_JAVA_OPTIONS"] = true
	skip["JDK_JAVA_OPTIONS"] = true
	if _, ok := skip["JAVA_TOOL_OPTIONS"]; !ok {
		skip["JAVA_TOOL_OPTIONS"] = true
	}
	var out []string
	for _, e := range os.Environ() {
		if i := strings.IndexByte(e, '='); i >= 0 && skip[e[:i]] {
			continue
		}
		out = append(out, e)
	}
	return append(out, extra...)
}

func assertSentinel(t *testing.T, dir, name string) {
	t.Helper()
	path := filepath.Join(dir, name)
	st, err := os.Stat(path)
	if err != nil {
		entries, _ := os.ReadDir(dir)
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("missing sentinel %s: %v (dir has %v)", path, err, names)
	}
	if st.IsDir() {
		t.Fatalf("%s is a directory", path)
	}
}

func junit4Jar(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	junit := jarOrDownload(t, dir, "junit/junit/4.13.2/junit-4.13.2.jar",
		"https://repo1.maven.org/maven2/junit/junit/4.13.2/junit-4.13.2.jar")
	ham := jarOrDownload(t, dir, "org/hamcrest/hamcrest-core/1.3/hamcrest-core-1.3.jar",
		"https://repo1.maven.org/maven2/org/hamcrest/hamcrest-core/1.3/hamcrest-core-1.3.jar")
	if junit == "" || ham == "" {
		return ""
	}
	return junit + string(os.PathListSeparator) + ham
}

func jarOrDownload(t *testing.T, dir, rel, url string) string {
	t.Helper()
	if p := m2(rel); p != "" {
		return p
	}
	dest := filepath.Join(dir, filepath.Base(rel))
	if err := download(url, dest); err != nil {
		t.Logf("download %s: %v", filepath.Base(rel), err)
		return ""
	}
	return dest
}

func platformClasspath(t *testing.T) string {
	t.Helper()
	var jars []string
	local := []string{
		"org/junit/platform/junit-platform-commons/1.14.4/junit-platform-commons-1.14.4.jar",
		"org/junit/platform/junit-platform-engine/1.14.4/junit-platform-engine-1.14.4.jar",
		"org/junit/platform/junit-platform-launcher/1.14.4/junit-platform-launcher-1.14.4.jar",
		"org/apiguardian/apiguardian-api/1.1.2/apiguardian-api-1.1.2.jar",
	}
	for _, rel := range local {
		p := m2(rel)
		if p == "" {
			return ""
		}
		jars = append(jars, p)
	}
	dir := t.TempDir()
	downloads := []struct{ rel, url string }{
		{"junit-jupiter-api-5.14.4.jar", "https://repo1.maven.org/maven2/org/junit/jupiter/junit-jupiter-api/5.14.4/junit-jupiter-api-5.14.4.jar"},
		{"junit-jupiter-engine-5.14.4.jar", "https://repo1.maven.org/maven2/org/junit/jupiter/junit-jupiter-engine/5.14.4/junit-jupiter-engine-5.14.4.jar"},
		{"opentest4j-1.3.0.jar", "https://repo1.maven.org/maven2/org/opentest4j/opentest4j/1.3.0/opentest4j-1.3.0.jar"},
	}
	for _, d := range downloads {
		if p := findM2ByName(d.rel); p != "" {
			jars = append(jars, p)
			continue
		}
		dest := filepath.Join(dir, d.rel)
		if err := download(d.url, dest); err != nil {
			t.Logf("download %s: %v", d.rel, err)
			return ""
		}
		jars = append(jars, dest)
	}
	return strings.Join(jars, string(os.PathListSeparator))
}

func m2(rel string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	p := filepath.Join(home, ".m2", "repository", filepath.FromSlash(rel))
	st, err := os.Stat(p)
	if err != nil || st.IsDir() || st.Size() == 0 {
		return ""
	}
	return p
}

func findM2ByName(name string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	root := filepath.Join(home, ".m2", "repository")
	var found string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if d.Name() == name && found == "" {
			found = path
		}
		return nil
	})
	return found
}

func download(url, dest string) error {
	cmd := exec.Command("curl", "-fsSL", "-o", dest, url)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return &downloadError{url: url, err: err, out: string(out)}
	}
	st, err := os.Stat(dest)
	if err != nil {
		return err
	}
	if st.Size() == 0 {
		return &downloadError{url: url, err: os.ErrInvalid, out: "empty file"}
	}
	return nil
}

type downloadError struct {
	url string
	err error
	out string
}

func (e *downloadError) Error() string {
	return e.url + ": " + e.err.Error() + " " + e.out
}

// constantPoolProbe reports whether the class file's constant pool gained a
// Methodref to io/skiptrace/Probe.start(String).
func constantPoolProbe(class []byte) (utf8 bool, method bool) {
	if len(class) < 10 || class[0] != 0xca || class[1] != 0xfe || class[2] != 0xba || class[3] != 0xbe {
		return false, false
	}
	count := int(class[8])<<8 | int(class[9])
	if count < 1 {
		return false, false
	}
	type ent struct {
		tag  int
		a, b int
		utf  string
	}
	ents := make([]ent, count)
	p := 10
	need := func(n int) bool { return n >= 0 && p+n <= len(class) }
	u2 := func() (int, bool) {
		if !need(2) {
			return 0, false
		}
		v := int(class[p])<<8 | int(class[p+1])
		p += 2
		return v, true
	}
	for i := 1; i < count; i++ {
		if !need(1) {
			return false, false
		}
		tag := int(class[p])
		p++
		e := ent{tag: tag}
		var ok bool
		switch tag {
		case 1:
			n, good := u2()
			if !good || !need(n) {
				return false, false
			}
			e.utf = string(class[p : p+n])
			p += n
		case 7, 8, 16, 19, 20:
			e.a, ok = u2()
			if !ok {
				return false, false
			}
		case 15:
			if !need(1) {
				return false, false
			}
			p++
			e.a, ok = u2()
			if !ok {
				return false, false
			}
		case 3, 4:
			if !need(4) {
				return false, false
			}
			p += 4
		case 5, 6:
			if !need(8) {
				return false, false
			}
			p += 8
			i++
		case 9, 10, 11, 12, 17, 18:
			e.a, ok = u2()
			if !ok {
				return false, false
			}
			e.b, ok = u2()
			if !ok {
				return false, false
			}
		default:
			return false, false
		}
		if i < len(ents) {
			ents[i] = e
		}
	}
	utfAt := func(i int) string {
		if i > 0 && i < len(ents) && ents[i].tag == 1 {
			return ents[i].utf
		}
		return ""
	}
	for _, e := range ents {
		if e.tag == 1 && e.utf == "io/skiptrace/Probe" {
			utf8 = true
		}
	}
	for _, e := range ents {
		if e.tag != 10 || e.a <= 0 || e.a >= len(ents) || e.b <= 0 || e.b >= len(ents) {
			continue
		}
		cls := ents[e.a]
		nat := ents[e.b]
		if cls.tag == 7 && utfAt(cls.a) == "io/skiptrace/Probe" &&
			nat.tag == 12 && utfAt(nat.a) == "start" && utfAt(nat.b) == "(Ljava/lang/String;)V" {
			method = true
		}
	}
	return utf8, method
}

const sampleJava = `public class Sample {
    public static void main(String[] args) {
        Sample s = new Sample();
        s.run(null);
        s.run("x");
    }

    public void run(Object arg) {
        try {
            int a = 1;
            int b = 2;
            int c = 3;
            int d = 4;
            int e = 5;
            int f = 6;
            int g = 7;
            int h = 8;
            int i = a + b + c + d + e + f + g + h;
            if (arg == null || i == 0) {
                return;
            }
            if (arg.hashCode() == 0) {
                return;
            }
        } catch (RuntimeException ex) {
            throw ex;
        }
    }
}
`

const fakeDescription = `package org.junit.runner;

public class Description {
    private final String className;
    private final String methodName;

    public Description(String className, String methodName) {
        this.className = className;
        this.methodName = methodName;
    }

    public String getClassName() {
        return className;
    }

    public String getMethodName() {
        return methodName;
    }
}
`

const fakeRunNotifier = `package org.junit.runner.notification;

import org.junit.runner.Description;

public class RunNotifier {
    public void fireTestStarted(Description description) {
        try {
            int a = 1;
            int b = 2;
            int c = 3;
            int d = 4;
            int e = 5;
            int f = 6;
            int g = 7;
            int h = 8;
            int i = 9;
            int j = 10;
            int k = a + b + c + d + e + f + g + h + i + j;
            if (description == null || k < 0) {
                return;
            }
            description.getClassName();
        } catch (RuntimeException ex) {
            throw ex;
        }
    }

    public void fireTestFinished(Description description) {
        try {
            if (description == null) {
                return;
            }
            description.getClassName();
        } catch (RuntimeException ex) {
            throw ex;
        }
    }
}
`

const fakeDrive = `import org.junit.runner.Description;
import org.junit.runner.notification.RunNotifier;

public class Drive {
    public static void main(String[] args) {
        RunNotifier n = new RunNotifier();
        Description nil = new Description("com.example.Foo", null);
        n.fireTestStarted(nil);
        n.fireTestFinished(nil);
        Description empty = new Description("com.example.Baz", "");
        n.fireTestStarted(empty);
        n.fireTestFinished(empty);
        Description messy = new Description("com.example.Bar", "a/b[0]");
        n.fireTestStarted(messy);
        n.fireTestFinished(messy);
    }
}
`

const defaultDrive = `import org.junit.runner.Description;
import org.junit.runner.notification.RunNotifier;

public class Drive {
    public static void main(String[] args) {
        RunNotifier n = new RunNotifier();
        Description d = new Description("com.example.Foo", "adds");
        n.fireTestStarted(d);
        n.fireTestFinished(d);
    }
}
`

const tinyJUnit4 = `package com.example;

import org.junit.Test;
import org.junit.runner.JUnitCore;

public class TinyTest {
    @Test public void adds() {}
    @Test public void reads() {}

    public static void main(String[] args) {
        org.junit.runner.Result r = JUnitCore.runClasses(TinyTest.class);
        if (!r.wasSuccessful()) {
            System.exit(1);
        }
    }
}
`

const tinyJUnit5 = `package com.example;

import org.junit.jupiter.api.Test;
import org.junit.platform.engine.discovery.DiscoverySelectors;
import org.junit.platform.launcher.Launcher;
import org.junit.platform.launcher.LauncherDiscoveryRequest;
import org.junit.platform.launcher.core.LauncherDiscoveryRequestBuilder;
import org.junit.platform.launcher.core.LauncherFactory;
import org.junit.platform.launcher.listeners.SummaryGeneratingListener;

public class Tiny5 {
    @Test
    void adds() {}

    public static void main(String[] args) {
        LauncherDiscoveryRequest request = LauncherDiscoveryRequestBuilder.request()
                .selectors(DiscoverySelectors.selectClass(Tiny5.class))
                .build();
        Launcher launcher = LauncherFactory.create();
        SummaryGeneratingListener listener = new SummaryGeneratingListener();
        launcher.registerTestExecutionListeners(listener);
        launcher.execute(request);
        if (listener.getSummary().getTestsFoundCount() != 1
                || listener.getSummary().getTotalFailureCount() > 0) {
            System.err.println(listener.getSummary());
            System.exit(1);
        }
    }
}
`
