# Java

Gradle `test` becomes one command per project. Maven `test` stays one command and, on the next run, executes only the tests that opened a changed file. `mvn verify` and other Maven goals stay one command: they skip or run as a whole.

## Maven

`mvn test` and `mvn surefire:test` (the program is `mvn` or `mvnw`) select tests inside that command. The reactor stays together, so a module can still see the modules it depends on.

```json
{
  "commands": [
    {
      "name": "java/core",
      "argv": ["mvn", "-B", "-q", "-o", "-pl", "core", "test"],
      "cwd": "."
    }
  ]
}
```

`-o` is Maven's offline switch. Resolve dependencies once before relying on it. You can list one `-pl` module per command when that module's dependencies are already available to Maven. `-am` runs the requested lifecycle in dependency modules too, so leave it on a command you want to keep as one reactor.

On a run that can skip, the line shows how many tests ran:

```text
PASS java/core tests=2/40
SKIP java/core (tests_matched) tests=0/40
```

skiptrace builds a small agent under `.skiptrace/agent` and passes it only on that command's `JAVA_TOOL_OPTIONS`. The agent marks each test boundary. The files and resources opened in a test's window are that test's inputs. A private or static method change selects a test when a class that test opened names the method. Any other change to a recorded file selects every test that listed that file.

These cases run the whole command:

- The first run, which has no per-test record yet.
- An ambiguous test window, class file, or source.
- A new file, because it changes a directory listing.
- A change to `pom.xml` or another build file listed below.
- A filtered run whose trace cannot be stored safely. The previous record is kept.

Per-test sources are left out of the command's shared file list, so editing one source does not by itself rerun every test. Directory listings stay on the command. A filtered run also keeps inputs the previous record saw and this run did not open, including a jar only a skipped test loaded.

A repository with no Maven build can compile and run in one command:

```json
{
  "commands": [
    {
      "name": "java/app",
      "argv": ["sh", "-c", "cd src && javac App.java AppTest.java && java AppTest"],
      "cwd": "."
    }
  ]
}
```

That command skips or runs as a whole. `target/` is not an input, so a later step that only opens class files will not notice a source edit. Keep compile and test in the same command when the tests do not open the sources themselves.

## Gradle

`gradle test` and `gradlew test` whose `settings.gradle` or `settings.gradle.kts` lists projects with string `include` calls become one command per project that has test sources. The root project is included when it has tests. The name gains the project path.

```json
{
  "commands": [
    {
      "name": "java",
      "argv": ["gradle", "test", "--no-daemon"],
      "cwd": "."
    }
  ]
}
```

Bare `gradle check` (and `gradlew check`) stays whole, because verification tasks can exist in projects that have no test sources.

The command stays whole when settings cannot be read safely: `includeBuild`, `includeFlat`, a non-literal `include`, an unparsed `projectDir`, or both settings files present. A project with no `src/test` sources whose build file mentions JUnit or a `test` task also stays whole, so a custom test layout is not dropped. Projects are not split into test classes. Compilation reads every source in the project, so one class at a time would not skip.

Gradle work done inside a daemon is outside the process skiptrace is watching. Pass `--no-daemon`, or set `org.gradle.daemon=false` in `gradle.properties`. Without that, the run is not recorded (`daemon_not_disabled`) and the next run cannot skip.

`build/` is not an input. Keep compile and test in the same command when the tests do not open the sources themselves.

## What reruns the command

These are inputs of every Java command when they exist: every `pom.xml`, `.mvn/**`, `mvnw`, `build.gradle`, `build.gradle.kts`, `settings.gradle`, `settings.gradle.kts`, `gradle.properties`, `gradle/wrapper/gradle-wrapper.properties`, `gradle/libs.versions.toml`, and `**/gradle.lockfile`.

Jars opened under `~/.m2/repository` and `~/.gradle/caches/modules-2` are inputs. Release versions rarely change. A SNAPSHOT jar whose bytes change reruns the tests that opened it.

## Names after the split

Gradle names follow the project: `java` and `:core` become `java/core`. `always_skip` of `java` skips the parent before the split. `always_run` of `java` runs every project it expands to, except a project whose own name matches `always_skip`. Maven `test` is one name for the whole command; `always_run` and `always_skip` match that name.
