package jest

import "strings"

// jflag is how one Jest CLI option takes its argument, and whether selecting
// a subset of files would change what the command does.
//
// value means the option consumes the next argv token when it is not written
// as --name=value. block means the command stays whole: the option shares one
// output, watches, shards, or chooses files with a graph this selector does
// not use. skipCopy means the option is known but must not be repeated on the
// filtered argv (the temporary config replaces it, or this package adds it).
type jflag struct {
	value    bool
	block    bool
	skipCopy bool
}

// jestLong is the Jest flag set this selector can rebuild.
//
// An unknown --name refuses selection. Guessing whether it consumes the next
// token could drop a test path or keep a flag as a path. An unknown
// --name=value does not consume the next token, so it stays on the command
// and Jest still has to accept it.
var jestLong = map[string]jflag{
	"all":                      {},
	"automock":                 {},
	"bail":                     {},
	"cache":                    {},
	"changedFilesWithAncestor": {block: true},
	"ci":                       {},
	"clearCache":               {block: true},
	"clearMocks":               {},
	"collectCoverage":          {block: true},
	"color":                    {},
	"colors":                   {},
	"coverage":                 {block: true},
	"debug":                    {},
	"detectLeaks":              {},
	"detectOpenHandles":        {},
	"errorOnDeprecated":        {},
	"expand":                   {},
	"findRelatedTests":         {block: true},
	"forceExit":                {},
	"help":                     {block: true},
	"init":                     {block: true},
	"injectGlobals":            {},
	"json":                     {skipCopy: true},
	"lastCommit":               {block: true},
	"listTests":                {block: true},
	"logHeapUsage":             {},
	"noStackTrace":             {},
	"notify":                   {},
	"onlyChanged":              {block: true},
	"onlyFailures":             {block: true},
	"passWithNoTests":          {},
	"randomize":                {},
	"resetMocks":               {},
	"resetModules":             {},
	"restoreMocks":             {},
	"runInBand":                {},
	"runTestsByPath":           {skipCopy: true},
	"showConfig":               {block: true},
	"showSeed":                 {},
	"silent":                   {},
	"skipFilter":               {},
	"testLocationInResults":    {},
	"updateSnapshot":           {},
	"useStderr":                {},
	"verbose":                  {},
	"version":                  {block: true},
	"watch":                    {block: true},
	"watchAll":                 {block: true},
	"watchman":                 {},
	"workerThreads":            {},

	"cacheDirectory":             {value: true},
	"changedSince":               {value: true, block: true},
	"collectCoverageFrom":        {value: true},
	"config":                     {value: true, skipCopy: true},
	"coverageDirectory":          {value: true},
	"coveragePathIgnorePatterns": {value: true},
	"coverageProvider":           {value: true},
	"coverageReporters":          {value: true},
	"coverageThreshold":          {value: true},
	"env":                        {value: true},
	"filter":                     {value: true},
	"globalSetup":                {value: true},
	"globalTeardown":             {value: true},
	"globals":                    {value: true},
	"haste":                      {value: true},
	"ignoreProjects":             {value: true, block: true},
	"maxConcurrency":             {value: true},
	"maxWorkers":                 {value: true},
	"moduleDirectories":          {value: true},
	"moduleFileExtensions":       {value: true},
	"moduleNameMapper":           {value: true},
	"modulePathIgnorePatterns":   {value: true},
	"modulePaths":                {value: true},
	"notifyMode":                 {value: true},
	"openHandlesTimeout":         {value: true},
	"outputFile":                 {value: true, skipCopy: true},
	"preset":                     {value: true},
	"prettierPath":               {value: true},
	"projects":                   {value: true, block: true},
	"reporters":                  {value: true},
	"resolver":                   {value: true},
	"rootDir":                    {value: true},
	"roots":                      {value: true},
	"runner":                     {value: true},
	"seed":                       {value: true},
	"selectProjects":             {value: true, block: true},
	"setupFiles":                 {value: true},
	"setupFilesAfterEnv":         {value: true},
	"shard":                      {value: true, block: true},
	"snapshotSerializers":        {value: true},
	"testEnvironment":            {value: true},
	"testEnvironmentOptions":     {value: true},
	"testFailureExitCode":        {value: true},
	"testMatch":                  {value: true},
	"testNamePattern":            {value: true, block: true},
	"testPathIgnorePatterns":     {value: true},
	"testPathPattern":            {value: true, block: true},
	"testRegex":                  {value: true},
	"testResultsProcessor":       {value: true},
	"testRunner":                 {value: true},
	"testSequencer":              {value: true},
	"testTimeout":                {value: true},
	"transform":                  {value: true},
	"transformIgnorePatterns":    {value: true},
	"unmockedModulePathPatterns": {value: true},
	"watchPathIgnorePatterns":    {value: true},
}

var jestShort = map[string]jflag{
	"b": {},
	"c": {value: true, skipCopy: true},
	"e": {},
	"f": {block: true},
	"h": {block: true},
	"i": {},
	"o": {block: true},
	"t": {value: true, block: true},
	"u": {},
	"v": {block: true},
	"w": {value: true},
}

// jestArgs is the part of a Jest argv this selector can repeat.
// positionals are the user's test filters. The filtered run replaces them
// with the files it actually executes.
type jestArgs struct {
	block       bool
	copy        []string
	jsonFlags   []string
	sawJSON     bool
	sawOutput   bool
	positionals []string
}

// parseJestArgs splits args after the jest binary.
// ok is false when a token might consume the next argument and this parser
// does not know if it does. block is true for a mode that must stay one command.
func parseJestArgs(args []string) (jestArgs, bool) {
	var p jestArgs
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			p.positionals = append(p.positionals, args[i+1:]...)
			return p, true
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			p.positionals = append(p.positionals, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			name, _, hasVal := strings.Cut(a[2:], "=")
			spec, ok := lookupLong(name)
			if !ok {
				if hasVal {
					// The value is attached, so the next token is still a
					// path or another flag. Keep it for Jest to accept or reject.
					p.copy = append(p.copy, a)
					continue
				}
				return jestArgs{}, false
			}
			if spec.block {
				p.block = true
				return p, true
			}
			if spec.value && !hasVal {
				if i+1 >= len(args) {
					return jestArgs{}, false
				}
				i++
				p.keep(spec, name, a, args[i])
				continue
			}
			p.keep(spec, name, a)
			continue
		}
		spec, hasVal, ok := lookupShort(a)
		if !ok {
			return jestArgs{}, false
		}
		if spec.block {
			p.block = true
			return p, true
		}
		if spec.value && !hasVal {
			if i+1 >= len(args) {
				return jestArgs{}, false
			}
			i++
			p.keep(spec, "", a, args[i])
			continue
		}
		p.keep(spec, "", a)
	}
	return p, true
}

func lookupLong(name string) (jflag, bool) {
	if spec, ok := jestLong[name]; ok {
		return spec, true
	}
	// Yargs exposes --no-<boolean> for every boolean option. A negation does
	// not take the next token. Negating a blocking option still blocks: the
	// command mentioned that mode.
	if rest, ok := strings.CutPrefix(name, "no-"); ok {
		if spec, ok := jestLong[rest]; ok && !spec.value {
			return spec, true
		}
	}
	return jflag{}, false
}

func lookupShort(a string) (spec jflag, hasVal, ok bool) {
	body := strings.TrimPrefix(a, "-")
	if n, _, hv := strings.Cut(body, "="); hv {
		spec, ok = jestShort[n]
		return spec, true, ok
	}
	if spec, ok = jestShort[body]; ok {
		return spec, false, true
	}
	if len(body) > 1 {
		if spec, ok = jestShort[body[:1]]; ok && spec.value {
			return spec, true, true
		}
	}
	return jflag{}, false, false
}

func (p *jestArgs) keep(spec jflag, name string, tokens ...string) {
	switch name {
	case "json":
		p.sawJSON = true
		p.jsonFlags = append(p.jsonFlags, tokens...)
		return
	case "outputFile":
		p.sawOutput = true
		p.jsonFlags = append(p.jsonFlags, tokens...)
		return
	}
	if spec.skipCopy {
		return
	}
	p.copy = append(p.copy, tokens...)
}
