package jest

// prepareConfig turns `jest --showConfig` into one temporary config.
//
// showConfig prints the resolved project, not the user's input file. Two
// fields do not round-trip as written: transform and moduleNameMapper are
// arrays of pairs, and Jest's normalizer only accepts the object form.
// Writing the array back would retarget the transform and drop the user's
// testMatch behavior. Anything this function cannot convert without changing
// which tests run returns ok false.
func prepareConfig(configs []map[string]any, global map[string]any) (map[string]any, bool) {
	if len(configs) != 1 || global == nil {
		return nil, false
	}
	if globalBlocks(global) {
		return nil, false
	}
	cfg := configs[0]
	if cfg == nil {
		return nil, false
	}
	if esm, ok := stringList(cfg["extensionsToTreatAsEsm"]); !ok || len(esm) > 0 {
		return nil, false
	}
	// cwd is computed. id is a hash of the previous config. preset is already
	// expanded into the resolved options; writing it again would apply it twice.
	delete(cfg, "cwd")
	delete(cfg, "id")
	delete(cfg, "preset")
	if !convertTransform(cfg) || !convertModuleNameMapper(cfg) || !separateMatchers(cfg) {
		return nil, false
	}
	if projects, ok := cfg["projects"]; ok && projects != nil {
		list, isList := projects.([]any)
		if !isList || len(list) > 0 {
			return nil, false
		}
		delete(cfg, "projects")
	}
	if !mergeGlobals(cfg, global) {
		return nil, false
	}
	return cfg, true
}

func globalBlocks(g map[string]any) bool {
	// These modes are the same whether they came from argv or from the config
	// file. A subset run would drop coverage output, stop early, or follow
	// Jest's changed-file graph instead of the recorded inputs.
	for _, name := range []string{
		"collectCoverage",
		"watch",
		"watchAll",
		"onlyChanged",
		"onlyFailures",
		"findRelatedTests",
		"lastCommit",
		"changedFilesWithAncestor",
	} {
		if b, ok := g[name].(bool); ok && b {
			return true
		}
	}
	for _, name := range []string{"changedSince", "testNamePattern", "shard"} {
		if s, ok := g[name].(string); ok && s != "" {
			return true
		}
	}
	return false
}

func convertTransform(cfg map[string]any) bool {
	raw, ok := cfg["transform"]
	if !ok {
		return false
	}
	arr, ok := raw.([]any)
	if !ok {
		_, isMap := raw.(map[string]any)
		return isMap
	}
	out := map[string]any{}
	for _, item := range arr {
		triple, ok := item.([]any)
		if !ok || len(triple) < 2 {
			return false
		}
		re, ok := triple[0].(string)
		if !ok || re == "" {
			return false
		}
		if _, dup := out[re]; dup {
			return false
		}
		path, ok := triple[1].(string)
		if !ok || path == "" {
			return false
		}
		var opts any = map[string]any{}
		if len(triple) >= 3 {
			opts = triple[2]
		}
		out[re] = []any{path, opts}
	}
	cfg["transform"] = out
	return true
}

func convertModuleNameMapper(cfg map[string]any) bool {
	raw, ok := cfg["moduleNameMapper"]
	if !ok || raw == nil {
		return true
	}
	arr, ok := raw.([]any)
	if !ok {
		_, isMap := raw.(map[string]any)
		return isMap
	}
	out := map[string]any{}
	for _, item := range arr {
		pair, ok := item.([]any)
		if !ok || len(pair) < 2 {
			return false
		}
		re, ok := pair[0].(string)
		if !ok {
			return false
		}
		if _, dup := out[re]; dup {
			return false
		}
		out[re] = pair[1]
	}
	if len(out) == 0 {
		delete(cfg, "moduleNameMapper")
		return true
	}
	cfg["moduleNameMapper"] = out
	return true
}

// separateMatchers keeps testMatch and testRegex from being written together.
// Jest rejects that pair even when one of them is empty. An empty testRegex
// next to a real testMatch is the default shape and means "use testMatch".
func separateMatchers(cfg map[string]any) bool {
	regex, regexOK := stringList(cfg["testRegex"])
	match, matchOK := stringList(cfg["testMatch"])
	if !regexOK || !matchOK {
		return false
	}
	if len(regex) > 0 && len(match) > 0 {
		return false
	}
	if len(regex) > 0 {
		delete(cfg, "testMatch")
		return true
	}
	delete(cfg, "testRegex")
	return true
}

func stringList(v any) ([]string, bool) {
	if v == nil {
		return nil, true
	}
	switch t := v.(type) {
	case string:
		return []string{t}, true
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

// globalKeys are execution options that live on globalConfig, not on the
// project object showConfig prints. Leaving them out would change timeouts,
// worker count, and the test sequencer. seed is not a config-file key in
// Jest 29; the CLI flag is copied instead.
var globalKeys = []string{
	"bail",
	"ci",
	"expand",
	"forceExit",
	"logHeapUsage",
	"maxConcurrency",
	"maxWorkers",
	"noStackTrace",
	"notify",
	"notifyMode",
	"openHandlesTimeout",
	"passWithNoTests",
	"randomize",
	"reporters",
	"showSeed",
	"silent",
	"testFailureExitCode",
	"testSequencer",
	"testTimeout",
	"useStderr",
	"verbose",
	"watchman",
	"workerThreads",
}

func mergeGlobals(cfg, global map[string]any) bool {
	for _, name := range globalKeys {
		if _, exists := cfg[name]; exists {
			continue
		}
		v, ok := global[name]
		if !ok || v == nil {
			continue
		}
		cfg[name] = v
	}
	snap, ok := global["updateSnapshot"]
	if !ok || snap == nil {
		return true
	}
	switch t := snap.(type) {
	case bool:
		cfg["updateSnapshot"] = t
	case string:
		switch t {
		case "all":
			cfg["updateSnapshot"] = true
		case "none":
			cfg["updateSnapshot"] = false
		case "new", "":
			// "new" is Jest's default. The config file only accepts a boolean.
		default:
			return false
		}
	default:
		return false
	}
	return true
}
