package java

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/besmiralia/skiptrace/internal/cmdsplit"
	"github.com/besmiralia/skiptrace/internal/model"
)

// gradleOpt describes one Gradle CLI flag. value flags take --name=value or
// the next argv. block flags are recognized and the command is not split.
// projectDir and settings select where a bare test task is discovered.
type gradleOpt struct {
	value      bool
	block      bool
	projectDir bool
	settings   bool
}

var gradleLong = map[string]gradleOpt{
	"--project-dir":            {value: true, projectDir: true},
	"--gradle-user-home":       {value: true},
	"--init-script":            {value: true},
	"--settings-file":          {value: true, settings: true},
	"--tests":                  {value: true},
	"--exclude-task":           {value: true},
	"--warning-mode":           {value: true},
	"--console":                {value: true},
	"--priority":               {value: true},
	"--include-build":          {value: true, block: true},
	"--build-file":             {value: true, block: true},
	"--help":                   {block: true},
	"--version":                {block: true},
	"--dry-run":                {block: true},
	"--continuous":             {block: true},
	"--profile":                {block: true},
	"--offline":                {},
	"--no-daemon":              {},
	"--daemon":                 {},
	"--quiet":                  {},
	"--warn":                   {},
	"--info":                   {},
	"--debug":                  {},
	"--stacktrace":             {},
	"--full-stacktrace":        {},
	"--parallel":               {},
	"--no-parallel":            {},
	"--continue":               {},
	"--rerun-tasks":            {},
	"--refresh-dependencies":   {},
	"--build-cache":            {},
	"--no-build-cache":         {},
	"--configuration-cache":    {},
	"--no-configuration-cache": {},
	"--scan":                   {},
	"--no-scan":                {},
}

var gradleShort = map[string]gradleOpt{
	"-p": {value: true, projectDir: true},
	"-g": {value: true},
	"-I": {value: true},
	"-c": {value: true, settings: true},
	"-x": {value: true},
	"-b": {value: true, block: true},
	"-h": {block: true},
	"-v": {block: true},
	"-m": {block: true},
	"-t": {block: true},
	"-q": {},
	"-w": {},
	"-i": {},
	"-d": {},
	"-s": {},
	"-S": {},
}

type gradleTask struct {
	raw     string
	bare    bool
	project string
	name    string
}

type gradleCmd struct {
	bin           string
	flags         []string
	tasks         []gradleTask
	projectDir    string
	projectDirSet bool
	settingsFile  string
	settingsSet   bool
	otherTask     bool
	runsTests     bool
	block         bool
}

func gradleBin(name string) bool {
	switch strings.ToLower(filepath.Base(name)) {
	case "gradle", "gradle.cmd", "gradlew", "gradlew.cmd":
		return true
	default:
		return false
	}
}

func parseGradle(argv []string) (gradleCmd, bool) {
	if len(argv) == 0 || !gradleBin(argv[0]) {
		return gradleCmd{}, false
	}
	p := gradleCmd{bin: argv[0]}
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		if a == "" || !strings.HasPrefix(a, "-") {
			if task, ok := classifyTask(a); ok {
				p.tasks = append(p.tasks, task)
			} else {
				p.otherTask = true
			}
			continue
		}
		if strings.HasPrefix(a, "-D") {
			if a == "-D" {
				p.block = true
			}
			p.flags = append(p.flags, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			key, val, hasVal := strings.Cut(a, "=")
			spec, known := gradleLong[key]
			if !known {
				if hasVal {
					p.flags = append(p.flags, a)
					continue
				}
				p.block = true
				continue
			}
			if spec.value {
				if !hasVal {
					if i+1 >= len(argv) {
						p.block = true
						return p.done()
					}
					i++
					val = argv[i]
					p.flags = append(p.flags, a, val)
				} else {
					p.flags = append(p.flags, a)
				}
				applyGradleValue(&p, spec, val)
				continue
			}
			p.flags = append(p.flags, a)
			if spec.block {
				p.block = true
			}
			continue
		}
		// -Pkey=value is one token. -P alone consumes the next argv.
		if strings.HasPrefix(a, "-P") {
			if a == "-P" {
				if i+1 >= len(argv) {
					p.block = true
					return p.done()
				}
				i++
				p.flags = append(p.flags, a, argv[i])
				continue
			}
			p.flags = append(p.flags, a)
			continue
		}
		key, val, hasVal := strings.Cut(a, "=")
		spec, known := gradleShort[key]
		if !known {
			p.block = true
			continue
		}
		if spec.value {
			if !hasVal {
				if i+1 >= len(argv) {
					p.block = true
					return p.done()
				}
				i++
				val = argv[i]
				p.flags = append(p.flags, a, val)
			} else {
				p.flags = append(p.flags, a)
			}
			applyGradleValue(&p, spec, val)
			continue
		}
		if hasVal {
			p.block = true
			continue
		}
		p.flags = append(p.flags, a)
		if spec.block {
			p.block = true
		}
	}
	return p.done()
}

func (p gradleCmd) done() (gradleCmd, bool) {
	p.runsTests = len(p.tasks) > 0 && !p.otherTask
	return p, true
}

func applyGradleValue(p *gradleCmd, spec gradleOpt, val string) {
	if spec.block {
		p.block = true
	}
	if spec.projectDir {
		p.projectDir = val
		p.projectDirSet = true
	}
	if spec.settings {
		p.settingsFile = val
		p.settingsSet = true
	}
}

func classifyTask(a string) (gradleTask, bool) {
	if a == "test" || a == "check" {
		return gradleTask{raw: a, bare: true, name: a}, true
	}
	project, name, ok := splitQualified(a)
	if !ok {
		return gradleTask{}, false
	}
	return gradleTask{raw: a, bare: false, project: project, name: name}, true
}

func splitQualified(task string) (project, name string, ok bool) {
	switch {
	case task == ":test" || task == ":check":
		return ":", task[1:], true
	case strings.HasSuffix(task, ":test"):
		name = "test"
	case strings.HasSuffix(task, ":check"):
		name = "check"
	default:
		return "", "", false
	}
	project = strings.TrimSuffix(task, ":"+name)
	if project == ":" || !strings.HasPrefix(project, ":") {
		return "", "", false
	}
	for _, part := range strings.Split(strings.TrimPrefix(project, ":"), ":") {
		if part == "" {
			return "", "", false
		}
	}
	return project, name, true
}

func expandGradle(ctx context.Context, repoRoot string, cmd model.Command, g gradleCmd) ([]model.Command, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if g.block {
		return []model.Command{cmd}, nil
	}
	bare, qual := splitTaskKinds(g.tasks)
	if len(bare) > 0 && len(qual) > 0 {
		return []model.Command{cmd}, nil
	}
	cwd := filepath.Join(repoRoot, filepath.FromSlash(cmd.Cwd))
	if len(qual) >= 2 {
		return expandQualified(cwd, cmd, g, qual), nil
	}
	if len(qual) == 1 || len(bare) == 0 {
		return []model.Command{cmd}, nil
	}
	return expandBare(ctx, cwd, cmd, g, bare)
}

func splitTaskKinds(tasks []gradleTask) (bare, qual []gradleTask) {
	for _, task := range tasks {
		if task.bare {
			bare = append(bare, task)
		} else {
			qual = append(qual, task)
		}
	}
	return bare, qual
}

func expandQualified(cwd string, cmd model.Command, g gradleCmd, tasks []gradleTask) []model.Command {
	root := cwd
	if g.projectDirSet {
		root = resolveAgainst(cwd, g.projectDir)
	}
	out := make([]model.Command, 0, len(tasks))
	for _, task := range tasks {
		dir, ok := qualifiedDir(task.project)
		if !ok {
			return []model.Command{cmd}
		}
		abs := root
		if dir != "." {
			abs = filepath.Join(root, filepath.FromSlash(dir))
		}
		rel, ok := relToCwd(cwd, abs)
		if !ok {
			return []model.Command{cmd}
		}
		out = append(out, model.Command{
			Name: cmdsplit.ChildName(cmd.Name, rel),
			Argv: gradleArgv(g.bin, g.flags, []string{task.raw}),
			Cwd:  cmd.Cwd,
			Lang: copyLang(cmd.Lang),
		})
	}
	cmdsplit.Sort(out)
	return out
}

func qualifiedDir(project string) (string, bool) {
	if project == ":" {
		return ".", true
	}
	body := strings.TrimPrefix(project, ":")
	if body == "" {
		return "", false
	}
	parts := strings.Split(body, ":")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", false
		}
	}
	dir := strings.Join(parts, "/")
	if leavesWorkDir(dir) {
		return "", false
	}
	return dir, true
}

func expandBare(ctx context.Context, cwd string, cmd model.Command, g gradleCmd, bare []gradleTask) ([]model.Command, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, task := range bare {
		// check can run verification tasks in projects with no test sources.
		if task.name == "check" {
			return []model.Command{cmd}, nil
		}
	}
	settingsPath, ok := findSettings(cwd, g)
	if !ok {
		return []model.Command{cmd}, nil
	}
	body, err := os.ReadFile(settingsPath)
	if err != nil {
		return keepWhole(ctx, cmd, err)
	}
	projects, err := parseSettings(string(body))
	if err != nil {
		return keepWhole(ctx, cmd, err)
	}
	settingsDir := filepath.Dir(settingsPath)
	type selected struct {
		rel  string
		path string
	}
	var units []selected
	for _, proj := range projects {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		abs := settingsDir
		if proj.dir != "." {
			if filepath.IsAbs(proj.dir) {
				abs = proj.dir
			} else {
				abs = filepath.Join(settingsDir, filepath.FromSlash(proj.dir))
			}
		}
		rel, ok := relToCwd(cwd, abs)
		if !ok {
			return []model.Command{cmd}, nil
		}
		state, err := projectTests(ctx, abs)
		if err != nil {
			return keepWhole(ctx, cmd, err)
		}
		switch state {
		case stateBlock:
			return []model.Command{cmd}, nil
		case stateOmit:
			continue
		}
		units = append(units, selected{rel: rel, path: proj.path})
	}
	if len(units) < 2 {
		return []model.Command{cmd}, nil
	}
	out := make([]model.Command, 0, len(units))
	for _, unit := range units {
		tasks := make([]string, len(bare))
		for i, task := range bare {
			tasks[i] = qualify(unit.path, task.name)
		}
		out = append(out, model.Command{
			Name: cmdsplit.ChildName(cmd.Name, unit.rel),
			Argv: gradleArgv(g.bin, g.flags, tasks),
			Cwd:  cmd.Cwd,
			Lang: copyLang(cmd.Lang),
		})
	}
	cmdsplit.Sort(out)
	return out, nil
}

func qualify(project, name string) string {
	if project == ":" {
		return ":" + name
	}
	return project + ":" + name
}

func gradleArgv(bin string, flags, tasks []string) []string {
	argv := make([]string, 0, 1+len(flags)+len(tasks))
	argv = append(argv, bin)
	argv = append(argv, flags...)
	argv = append(argv, tasks...)
	return argv
}

func findSettings(cwd string, g gradleCmd) (string, bool) {
	if g.settingsSet {
		return resolveAgainst(cwd, g.settingsFile), true
	}
	projectDir := cwd
	if g.projectDirSet {
		projectDir = resolveAgainst(cwd, g.projectDir)
	}
	groovy := filepath.Join(projectDir, "settings.gradle")
	kts := filepath.Join(projectDir, "settings.gradle.kts")
	_, errG := os.Stat(groovy)
	_, errK := os.Stat(kts)
	if errG == nil && errK == nil {
		return "", false
	}
	if errG != nil && !os.IsNotExist(errG) {
		return "", false
	}
	if errK != nil && !os.IsNotExist(errK) {
		return "", false
	}
	if errG == nil {
		return groovy, true
	}
	if errK == nil {
		return kts, true
	}
	return "", false
}

const (
	stateOmit = iota
	stateInclude
	stateBlock
)

// projectTests reports whether dir is its own test command.
// A regular test source under src/test includes it. With none, a build file
// that mentions a test runner blocks the whole split: the tests may not live
// under src/test, and omitting the project would skip them. A build file that
// mentions none of those markers, or no build file at all, omits the project.
func projectTests(ctx context.Context, dir string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	found, err := hasTestSources(ctx, filepath.Join(dir, "src", "test"))
	if err != nil {
		return 0, err
	}
	if found {
		return stateInclude, nil
	}
	for _, name := range []string{"build.gradle", "build.gradle.kts"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return 0, err
		}
		if mentionsTests(string(b)) {
			return stateBlock, nil
		}
	}
	return stateOmit, nil
}

func hasTestSources(ctx context.Context, root string) (bool, error) {
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if !info.IsDir() {
		return false, nil
	}
	found := false
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		if testExt(d.Name()) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return found, nil
}

func testExt(name string) bool {
	for _, ext := range []string{".java", ".kt", ".kts", ".scala", ".groovy"} {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
}

func mentionsTests(s string) bool {
	for _, marker := range []string{
		"junit",
		"testng",
		"useJUnitPlatform",
		"src/test",
		"androidTest",
		"tasks.test",
		"task test",
		`tasks.named("test"`,
	} {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return false
}
