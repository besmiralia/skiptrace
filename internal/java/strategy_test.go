package java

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

func expand(t *testing.T, root string, cmd model.Command) []model.Command {
	t.Helper()
	got, err := New().Expand(context.Background(), root, cmd)
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	return got
}

func same(t *testing.T, root string, cmd model.Command) {
	t.Helper()
	got := expand(t, root, cmd)
	if len(got) != 1 || !reflect.DeepEqual(got[0], cmd) {
		t.Fatalf("command changed:\n got %#v\nwant %#v", got, cmd)
	}
}

func writeTestSource(t *testing.T, dir, rel string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, rel), "class T {}\n")
}

func TestID(t *testing.T) {
	if New().ID() != "java" {
		t.Fatalf("id %q", New().ID())
	}
}

func TestApplies(t *testing.T) {
	s := New()
	trueArgv := [][]string{
		{"gradle", "test"},
		{"gradle", "--no-daemon", "test"},
		{"gradlew", "check"},
		{"gradle", ":core:test"},
		{"gradle", "test", "check"},
		{"gradle", "--include-build", "extra", "test"},
		{"gradle", "-Dorg.gradle.jvmargs=-Xmx1g", "test"},
	}
	for _, argv := range trueArgv {
		if !s.Applies(argv) {
			t.Errorf("Applies(%q) = false", argv)
		}
	}
	falseArgv := [][]string{
		{"sh", "-c", "cd src && javac App.java AppTest.java && java AppTest"},
		{"pytest"},
		{"go", "test", "./..."},
		{"node", "--test"},
		{"npm", "test"},
		{"mvn", "test"},
		{"./mvnw", "verify"},
		{"mvn", "clean"},
		{"mvn", "package"},
		{"mvn", "-l", "test"},
		{"mvn", "--version"},
		{"gradle", "build"},
		{"gradle", "test", "build"},
		{"gradle", "--version"},
		{"gradle"},
	}
	for _, argv := range falseArgv {
		if s.Applies(argv) {
			t.Errorf("Applies(%q) = true", argv)
		}
	}
}

func TestMavenReactorStaysWhole(t *testing.T) {
	root := t.TempDir()
	for _, argv := range [][]string{
		{"mvn", "test"},
		{"./mvnw", "verify"},
		{"mvn", "-pl", "core,api", "test"},
		{"mvn", "-pl", "core,api", "-am", "test"},
		{"mvn", "-pl", "core", "test"},
	} {
		same(t, root, model.Command{Name: "java", Argv: argv, Cwd: ".", Lang: []string{"java"}})
	}
}

func TestGradleSplitsIncludedProjects(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "include 'core', 'api'\n")
	writeTestSource(t, root, "core/src/test/java/CoreTest.java")
	writeTestSource(t, root, "api/src/test/java/ApiTest.java")
	got := expand(t, root, model.Command{
		Name: "java",
		Argv: []string{"gradle", "--no-daemon", "test"},
		Cwd:  ".",
		Lang: []string{"java"},
	})
	want := []model.Command{
		{Name: "java/api", Argv: []string{"gradle", "--no-daemon", ":api:test"}, Cwd: ".", Lang: []string{"java"}},
		{Name: "java/core", Argv: []string{"gradle", "--no-daemon", ":core:test"}, Cwd: ".", Lang: []string{"java"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gradle:\n got %#v\nwant %#v", got, want)
	}
}

func TestGradleIncludeBuildStaysWhole(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "include 'core', 'api'\nincludeBuild 'build-logic'\n")
	writeTestSource(t, root, "core/src/test/java/CoreTest.java")
	writeTestSource(t, root, "api/src/test/java/ApiTest.java")
	cmd := model.Command{Name: "java", Argv: []string{"gradle", "--no-daemon", "test"}, Cwd: "."}
	same(t, root, cmd)
}

func TestGradleIncludeFlatStaysWhole(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "include 'core', 'api'\nincludeFlat 'shared'\n")
	writeTestSource(t, root, "core/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	cmd := model.Command{Name: "java", Argv: []string{"gradle", "test"}, Cwd: "."}
	same(t, root, cmd)
}

func TestGradleNonStringIncludeStaysWhole(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "include 'core', 'api', name\n")
	writeTestSource(t, root, "core/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	cmd := model.Command{Name: "java", Argv: []string{"gradle", "test"}, Cwd: "."}
	same(t, root, cmd)
}

func TestGradleOmitsProjectWithoutTests(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "include 'core', 'lib'\n")
	writeTestSource(t, root, "core/src/test/java/T.java")
	writeFile(t, filepath.Join(root, "lib", "build.gradle"), "plugins {\n    id 'java-library'\n}\n")
	cmd := model.Command{Name: "java", Argv: []string{"gradle", "test"}, Cwd: "."}
	same(t, root, cmd)
}

func TestGradleOmitsBoringProjectAndSplitsTheRest(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "include 'core', 'api', 'lib'\n")
	writeTestSource(t, root, "core/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	writeFile(t, filepath.Join(root, "lib", "build.gradle"), "plugins { id 'java-library' }\n")
	got := expand(t, root, model.Command{Name: "java", Argv: []string{"gradle", "test"}, Cwd: "."})
	if len(got) != 2 || got[0].Name != "java/api" || got[1].Name != "java/core" {
		t.Fatalf("omit lib: %#v", got)
	}
}

func TestGradleJUnitWithoutSourcesStaysWhole(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "include 'core', 'api', 'lib'\n")
	writeTestSource(t, root, "core/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	writeFile(t, filepath.Join(root, "lib", "build.gradle"), "dependencies {\n    testImplementation 'junit:junit:4.13.2'\n}\n")
	cmd := model.Command{Name: "java", Argv: []string{"gradle", "--no-daemon", "test"}, Cwd: "."}
	same(t, root, cmd)
}

func TestExpandCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New().Expand(ctx, t.TempDir(), model.Command{
		Name: "java",
		Argv: []string{"mvn", "test"},
		Cwd:  ".",
	})
	if err != ctx.Err() {
		t.Fatalf("err=%v want %v", err, ctx.Err())
	}
	_, err = New().Expand(ctx, t.TempDir(), model.Command{
		Name: "py",
		Argv: []string{"pytest"},
		Cwd:  ".",
	})
	if err != ctx.Err() {
		t.Fatalf("pytest err=%v want %v", err, ctx.Err())
	}
}

func TestGradleBareCheckStaysWhole(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "include('core', 'api', 'lint')\n")
	writeTestSource(t, root, "core/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	writeFile(t, filepath.Join(root, "lint", "build.gradle"), "plugins { id 'base' }\ncheck.dependsOn(tasks.register('lintSources'))\n")
	same(t, root, model.Command{Name: "java", Argv: []string{"gradle", "check"}, Cwd: "."})
	same(t, root, model.Command{Name: "java", Argv: []string{"gradle", "test", "check"}, Cwd: "."})
}

func TestGradleQualifiedTasks(t *testing.T) {
	root := t.TempDir()
	got := expand(t, root, model.Command{
		Name: "java",
		Argv: []string{"gradle", "--no-daemon", ":core:test", ":api:check"},
		Cwd:  ".",
	})
	want := []model.Command{
		{Name: "java/api", Argv: []string{"gradle", "--no-daemon", ":api:check"}, Cwd: "."},
		{Name: "java/core", Argv: []string{"gradle", "--no-daemon", ":core:test"}, Cwd: "."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("qualified:\n got %#v\nwant %#v", got, want)
	}
	cmd := model.Command{Name: "java", Argv: []string{"gradle", ":core:test"}, Cwd: "."}
	writeFile(t, filepath.Join(root, "settings.gradle"), "include 'core', 'api'\n")
	writeTestSource(t, root, "core/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	same(t, root, cmd)
	same(t, root, model.Command{Name: "java", Argv: []string{"gradle", "test", ":core:test"}, Cwd: "."})
}

func TestGradleSettingsCommentsAndTripleQuote(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "// \"\"\"\ninclude /* // */ 'core', 'api'\n")
	writeTestSource(t, root, "core/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	got := expand(t, root, model.Command{Name: "java", Argv: []string{"gradle", "test"}, Cwd: "."})
	if len(got) != 2 || got[0].Argv[len(got[0].Argv)-1] != ":api:test" {
		t.Fatalf("comments: %#v", got)
	}

	root = t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "include 'core', 'api'\ndef banner = \"\"\"\nnope\n\"\"\"\n")
	writeTestSource(t, root, "core/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	cmd := model.Command{Name: "java", Argv: []string{"gradle", "test"}, Cwd: "."}
	same(t, root, cmd)
}

func TestGradleProjectDirOverride(t *testing.T) {
	root := t.TempDir()
	script := "include 'core', 'api'\nproject(\":core\").projectDir = file(\"modules/core\")\n"
	writeFile(t, filepath.Join(root, "settings.gradle"), script)
	writeTestSource(t, root, "modules/core/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	got := expand(t, root, model.Command{Name: "java", Argv: []string{"gradle", "test"}, Cwd: "."})
	want := []model.Command{
		{Name: "java/api", Argv: []string{"gradle", ":api:test"}, Cwd: "."},
		{Name: "java/modules/core", Argv: []string{"gradle", ":core:test"}, Cwd: "."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("projectDir:\n got %#v\nwant %#v", got, want)
	}
}

func TestGradleOtherProjectDirStaysWhole(t *testing.T) {
	root := t.TempDir()
	script := "include 'core', 'api'\nproject(\":api\").projectDir = \"api\"\n"
	writeFile(t, filepath.Join(root, "settings.gradle"), script)
	writeTestSource(t, root, "core/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	cmd := model.Command{Name: "java", Argv: []string{"gradle", "test"}, Cwd: "."}
	same(t, root, cmd)
}

func TestGradleEscapedProjectDirStaysWhole(t *testing.T) {
	root := t.TempDir()
	script := "include 'core', 'api'\nproject(\":core\").projectDir = file(\"../outside\")\n"
	writeFile(t, filepath.Join(root, "settings.gradle"), script)
	writeTestSource(t, root, "core/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	cmd := model.Command{Name: "java", Argv: []string{"gradle", "test"}, Cwd: "."}
	same(t, root, cmd)
}

func TestGradleBothSettingsFilesStayWhole(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "include 'core', 'api'\n")
	writeFile(t, filepath.Join(root, "settings.gradle.kts"), "include(\"core\", \"api\")\n")
	writeTestSource(t, root, "core/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	cmd := model.Command{Name: "java", Argv: []string{"gradle", "test"}, Cwd: "."}
	same(t, root, cmd)
}

func TestGradleKotlinSettingsAndNestedPath(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle.kts"), "include(\"services:orders\", \"api\")\n")
	writeTestSource(t, root, "services/orders/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	got := expand(t, root, model.Command{Name: "java", Argv: []string{"gradle", "test"}, Cwd: "."})
	want := []model.Command{
		{Name: "java/api", Argv: []string{"gradle", ":api:test"}, Cwd: "."},
		{Name: "java/services/orders", Argv: []string{"gradle", ":services:orders:test"}, Cwd: "."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("kts:\n got %#v\nwant %#v", got, want)
	}
}

func TestGradleProjectDirFlag(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "sub", "settings.gradle"), "include 'core', 'api'\n")
	writeTestSource(t, root, "sub/core/src/test/java/T.java")
	writeTestSource(t, root, "sub/api/src/test/java/T.java")
	got := expand(t, root, model.Command{
		Name: "java",
		Argv: []string{"gradle", "-p", "sub", "test"},
		Cwd:  ".",
	})
	want := []model.Command{
		{Name: "java/sub/api", Argv: []string{"gradle", "-p", "sub", ":api:test"}, Cwd: "."},
		{Name: "java/sub/core", Argv: []string{"gradle", "-p", "sub", ":core:test"}, Cwd: "."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("-p:\n got %#v\nwant %#v", got, want)
	}
}

func TestGradleRootProjectWithTests(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "include 'core'\n")
	writeTestSource(t, root, "src/test/java/T.java")
	writeTestSource(t, root, "core/src/test/java/T.java")
	got := expand(t, root, model.Command{Name: "java", Argv: []string{"gradle", "test"}, Cwd: "."})
	want := []model.Command{
		{Name: "java", Argv: []string{"gradle", ":test"}, Cwd: "."},
		{Name: "java/core", Argv: []string{"gradle", ":core:test"}, Cwd: "."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("root:\n got %#v\nwant %#v", got, want)
	}
}

func TestGradleTestSourceExtensions(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "include 'kt', 'groovy', 'notes'\n")
	writeTestSource(t, root, "kt/src/test/kotlin/A.kt")
	writeTestSource(t, root, "groovy/src/test/groovy/A.groovy")
	writeTestSource(t, root, "notes/src/test/notes.txt")
	got := expand(t, root, model.Command{Name: "java", Argv: []string{"gradle", "test"}, Cwd: "."})
	if len(got) != 2 || got[0].Name != "java/groovy" || got[1].Name != "java/kt" {
		t.Fatalf("extensions: %#v", got)
	}
}

func TestGradleBlockFlagsStayWhole(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "settings.gradle"), "include 'core', 'api'\n")
	writeTestSource(t, root, "core/src/test/java/T.java")
	writeTestSource(t, root, "api/src/test/java/T.java")
	for _, argv := range [][]string{
		{"gradle", "-m", "test"},
		{"gradle", "--continuous", "test"},
		{"gradle", "-b", "other.gradle", "test"},
		{"gradle", "--dry-run", "test"},
		{"gradle", "-D", "test"},
	} {
		same(t, root, model.Command{Name: "java", Argv: argv, Cwd: "."})
	}
}

func TestExpandLeavesOtherPrograms(t *testing.T) {
	cmd := model.Command{Name: "py", Argv: []string{"pytest", "tests"}, Cwd: "."}
	same(t, t.TempDir(), cmd)
}
