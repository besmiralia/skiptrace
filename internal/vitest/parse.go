package vitest

import "strings"

// blockWords are Vitest modes that share one process-wide output, keep a
// process running, or select tests vitest itself will filter. Seeing one of
// them, as a flag or as a bare word, means the original command stays whole.
var blockWords = []string{
	"watch",
	"coverage",
	"shard",
	"browser",
	"ui",
	"typecheck",
	"related",
	"changed",
	"since-last-run",
	"project",
	"workspace",
}

// flagSpec is how one long option takes its argument.
//
// value means the next argv token is the option's argument when the flag is
// not written as --name=value. block means the option shares one output or is
// not a single test run, so the command stays whole. The other fields record
// flags Select rewrites instead of copying: --run is replaced by the run
// subcommand, --config is loaded by the wrapper, and --reporter is appended
// inside that wrapper so a reporter from the config is not dropped.
type flagSpec struct {
	value    bool
	block    bool
	run      bool
	config   bool
	root     bool
	reporter bool
}

// longFlags is the Vitest 3.2 option set this selector can rebuild.
//
// An unknown --name stays whole: guessing whether it consumes the next token
// could drop a test file or pass a flag as a path. An unknown --name=value
// does not consume the next token, so it is copied onto list and run.
// Options that are not listed here and that do not take a separate token are
// still copied when they are written with '='.
var longFlags = map[string]flagSpec{
	"run": {run: true},

	"help":         {block: true},
	"version":      {block: true},
	"standalone":   {block: true},
	"mergeReports": {block: true},
	"api":          {block: true},
	"open":         {block: true},
	"outputFile":   {block: true},
	"inspect":      {block: true},
	"inspectBrk":   {block: true},
	"inspect-brk":  {block: true},

	"update":                           {},
	"isolate":                          {},
	"globals":                          {},
	"dom":                              {},
	"passWithNoTests":                  {},
	"logHeapUsage":                     {},
	"allowOnly":                        {},
	"dangerouslyIgnoreUnhandledErrors": {},
	"hideSkippedTests":                 {},
	"expandSnapshotDiff":               {},
	"disableConsoleIntercept":          {},
	"printConsoleTrace":                {},
	"includeTaskLocation":              {},
	"fileParallelism":                  {},
	"color":                            {},
	"no-color":                         {},
	"clearScreen":                      {},

	"config":            {value: true, config: true},
	"root":              {value: true, root: true},
	"dir":               {value: true},
	"mode":              {value: true},
	"testNamePattern":   {value: true},
	"testTimeout":       {value: true},
	"hookTimeout":       {value: true},
	"teardownTimeout":   {value: true},
	"retry":             {value: true},
	"bail":              {value: true},
	"maxWorkers":        {value: true},
	"minWorkers":        {value: true},
	"maxConcurrency":    {value: true},
	"environment":       {value: true},
	"pool":              {value: true},
	"exclude":           {value: true},
	"slowTestThreshold": {value: true},
	"attachmentsDir":    {value: true},
	"configLoader":      {value: true},
	"reporter":          {value: true, reporter: true},
	"reporters":         {value: true, reporter: true},
}

// shortFlags mirrors the single-letter options Vitest 3.2 registers.
// A cluster such as -ct is not accepted: the second letter might be a value
// or another flag, and guessing would change the command.
var shortFlags = map[byte]flagSpec{
	'c': {value: true, config: true},
	'r': {value: true, root: true},
	't': {value: true},
	'u': {},
	'w': {block: true},
	'h': {block: true},
	'v': {block: true},
}

// vitestArgs is the part of a vitest command Select can rebuild.
// flags are copied onto both the list command and the run command.
// config and root are also kept separately so list output can be resolved
// against the same directory Vitest used. reporters are not copied as CLI
// flags; the wrapper appends them to the reporters from the config file.
type vitestArgs struct {
	block       bool
	run         bool
	flags       []string
	config      string
	hasConfig   bool
	root        string
	reporters   []string
	positionals []string
}

func parseVitestArgs(args []string) vitestArgs {
	var p vitestArgs
	sawWord := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			// Tokens after -- are not file filters for Vitest 3.2's CLI.
			// Leaving them off would drop a path, so the command stays whole.
			p.block = true
			return p
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			if !sawWord {
				sawWord = true
				switch a {
				case "run":
					p.run = true
					continue
				case "watch", "dev", "related", "bench", "list", "init":
					// dev is watch mode. The others are not a single test run.
					p.block = true
					return p
				}
			}
			if blockedToken(a) {
				p.block = true
				return p
			}
			p.positionals = append(p.positionals, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			if !p.consumeLong(&i, args) {
				return p
			}
			continue
		}
		if !p.consumeShort(&i, args) {
			return p
		}
	}
	return p
}

func (p *vitestArgs) consumeLong(i *int, args []string) bool {
	a := args[*i]
	name, val, hasVal := strings.Cut(strings.TrimPrefix(a, "--"), "=")
	if name == "" || name == "no-run" {
		p.block = true
		return false
	}
	if blockedName(name) {
		p.block = true
		return false
	}
	spec, ok := longFlags[name]
	if !ok && strings.HasPrefix(name, "no-") {
		base, baseOK := longFlags[strings.TrimPrefix(name, "no-")]
		// --no-isolate is the boolean negation. A valued flag does not take
		// that form, so an unknown --no-name stays whole.
		if baseOK && !base.value && !base.block && !base.run && !base.config && !base.reporter {
			if hasVal {
				p.block = true
				return false
			}
			p.flags = append(p.flags, a)
			return true
		}
	}
	if !ok {
		if hasVal {
			p.flags = append(p.flags, a)
			return true
		}
		p.block = true
		return false
	}
	if spec.block {
		p.block = true
		return false
	}
	if spec.run {
		p.run = true
		if hasVal {
			p.block = true
			return false
		}
		return true
	}
	if spec.value && !hasVal {
		if *i+1 >= len(args) || args[*i+1] == "" || strings.HasPrefix(args[*i+1], "-") {
			p.block = true
			return false
		}
		*i++
		val = args[*i]
	}
	if spec.value && val == "" {
		p.block = true
		return false
	}
	if spec.reporter {
		p.reporters = append(p.reporters, val)
		return true
	}
	if spec.config {
		p.config = val
		p.hasConfig = true
		return true
	}
	if spec.root {
		p.root = val
	}
	if spec.value && !hasVal {
		p.flags = append(p.flags, a, val)
		return true
	}
	p.flags = append(p.flags, a)
	return true
}

func (p *vitestArgs) consumeShort(i *int, args []string) bool {
	a := args[*i]
	body := strings.TrimPrefix(a, "-")
	name, val, hasVal := strings.Cut(body, "=")
	if len(name) != 1 {
		p.block = true
		return false
	}
	spec, ok := shortFlags[name[0]]
	if !ok || spec.block {
		p.block = true
		return false
	}
	if spec.value && !hasVal {
		if *i+1 >= len(args) || args[*i+1] == "" || strings.HasPrefix(args[*i+1], "-") {
			p.block = true
			return false
		}
		*i++
		val = args[*i]
	}
	if spec.value && val == "" {
		p.block = true
		return false
	}
	if spec.config {
		p.config = val
		p.hasConfig = true
		return true
	}
	if spec.root {
		p.root = val
	}
	if spec.value && !hasVal {
		p.flags = append(p.flags, a, val)
		return true
	}
	p.flags = append(p.flags, a)
	return true
}

func blockedName(name string) bool {
	base := name
	if strings.HasPrefix(base, "no-") {
		base = strings.TrimPrefix(base, "no-")
	}
	for _, word := range blockWords {
		if base == word || strings.HasPrefix(base, word+".") {
			return true
		}
	}
	return false
}

func blockedToken(token string) bool {
	for _, word := range blockWords {
		if token == word {
			return true
		}
	}
	return false
}
