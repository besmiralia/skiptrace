package vitest

import (
	"os"
	"strconv"
	"strings"
)

// reporterSource is the Vitest 3.2 reporter the test process loads.
//
// It walks Vite's ModuleNode.importedModules from each test file. A module
// imported by two tests is recorded on both, because each walk has its own
// seen set. importers are not walked: those are dependents, and following
// them would attach the runner's modules to every file. Dynamic imports that
// ran are already in importedModules. Files read with fs never enter this
// graph; the observer reports those, and the engine attaches the ones no
// test file claimed.
const reporterSource = `import fs from "node:fs"
import path from "node:path"

function walk(mod, seen, files) {
  if (!mod || seen.has(mod)) return
  seen.add(mod)
  if (typeof mod.file === "string" && mod.file) files.push(mod.file)
  const kids = mod.importedModules
  if (kids && typeof kids[Symbol.iterator] === "function") {
    for (const child of kids) walk(child, seen, files)
  }
}

function nodesFor(graph, moduleId) {
  const out = []
  if (!graph) return out
  const byFile = graph.getModulesByFile?.(moduleId)
  if (byFile) {
    for (const node of byFile) out.push(node)
  }
  const byId = graph.getModuleById?.(moduleId)
  if (byId) out.push(byId)
  return out
}

function repoPath(root, file) {
  if (!file || !path.isAbsolute(file)) return ""
  let st
  try {
    st = fs.statSync(file)
  } catch {
    return ""
  }
  if (!st.isFile()) return ""
  const rel = path.relative(root, file)
  if (!rel || rel === ".." || rel.startsWith(".." + path.sep) || path.isAbsolute(rel)) return ""
  return rel.split(path.sep).join("/")
}

function cwdKey(cwd, moduleId) {
  if (!moduleId) return ""
  // A query is a Vite id suffix, not part of the path Vitest lists.
  const q = moduleId.indexOf("?")
  const id = q >= 0 ? moduleId.slice(0, q) : moduleId
  if (!path.isAbsolute(id)) return ""
  const rel = path.relative(cwd, id)
  if (!rel || rel === ".." || rel.startsWith(".." + path.sep) || path.isAbsolute(rel)) return ""
  return rel.split(path.sep).join("/")
}

export default class SkiptraceReporter {
  onInit(vitest) {
    this.vitest = vitest
  }
  onTestRunEnd(modules) {
    try {
      this.write(modules || [])
    } catch {
      // A missing report makes Collect fail open. The tests still ran.
    }
  }
  write(modules) {
    const root = process.env.SKIPTRACE_VITEST_ROOT
    const cwd = process.env.SKIPTRACE_VITEST_CWD
    const report = process.env.SKIPTRACE_VITEST_REPORT
    const out = {}
    for (const mod of modules) {
      const key = cwdKey(cwd, mod.moduleId)
      if (!key) continue
      const vite = mod.project?.vite || this.vitest?.vite
      const q = typeof mod.moduleId === "string" ? mod.moduleId.indexOf("?") : -1
      const fileId = q >= 0 ? mod.moduleId.slice(0, q) : mod.moduleId
      // ModuleNode.importedModules is the compat graph. The ssr environment
      // graph is the same edges when the compat graph has not been filled.
      // A query on the id is not part of the filename, so try the file path too.
      let nodes = nodesFor(vite?.moduleGraph, mod.moduleId)
      if (nodes.length === 0 && fileId !== mod.moduleId) nodes = nodesFor(vite?.moduleGraph, fileId)
      if (nodes.length === 0) nodes = nodesFor(vite?.environments?.ssr?.moduleGraph, fileId)
      const seen = new Set()
      const files = []
      for (const node of nodes) walk(node, seen, files)
      const paths = []
      const have = new Set()
      for (const file of files) {
        const rel = repoPath(root, file)
        if (!rel || have.has(rel)) continue
        have.add(rel)
        paths.push(rel)
      }
      paths.sort()
      const state = typeof mod.state === "function" ? mod.state() : ""
      const ok = typeof mod.ok === "function" ? mod.ok() === true : false
      out[key] = {
        paths,
        passed: state === "passed" && ok,
        statusKnown: state === "passed" || state === "failed" || state === "skipped",
      }
    }
    const tmp = report + ".tmp"
    fs.writeFileSync(tmp, JSON.stringify(out))
    fs.renameSync(tmp, report)
  }
}
`

func writeReporter(path string) error {
	return os.WriteFile(path, []byte(reporterSource), 0o644)
}

// writeWrapper writes a Vitest config that loads the user's config and appends
// the skiptrace reporter. Vitest 3.2 replaces config reporters when --reporter
// is passed on the CLI, so the reporter is added in the config object instead.
// The file lives under node_modules/.vite, which skiptrace already treats as
// an output, and Node can resolve the vitest package from there.
func writeWrapper(path, userConfig string) error {
	var b strings.Builder
	b.WriteString("function list(value) {\n")
	b.WriteString("  if (value == null) return []\n")
	b.WriteString("  return Array.isArray(value) ? value.slice() : [value]\n")
	b.WriteString("}\n")
	b.WriteString("function withReporter(existing) {\n")
	b.WriteString("  const cli = list(JSON.parse(process.env.SKIPTRACE_VITEST_CLI_REPORTERS || \"[]\"))\n")
	b.WriteString("  const out = list(existing)\n")
	b.WriteString("  if (out.length === 0 && cli.length === 0) out.push(\"default\")\n")
	b.WriteString("  for (const name of cli) out.push(name)\n")
	b.WriteString("  out.push(process.env.SKIPTRACE_VITEST_REPORTER)\n")
	b.WriteString("  return out\n")
	b.WriteString("}\n")
	if userConfig != "" {
		quoted, ok := jsImportPath(userConfig)
		if !ok {
			return os.ErrInvalid
		}
		b.WriteString("import userMod from ")
		b.WriteString(quoted)
		b.WriteString("\n")
		b.WriteString("export default async (env) => {\n")
		b.WriteString("  let user = userMod\n")
		b.WriteString("  if (user && typeof user === \"object\" && user.__esModule && user.default) user = user.default\n")
		b.WriteString("  if (typeof user === \"function\") user = await user(env)\n")
		b.WriteString("  if (user != null && typeof user.then === \"function\") user = await user\n")
		b.WriteString("  if (user == null || typeof user !== \"object\") user = {}\n")
		b.WriteString("  const test = Object.assign({}, user.test)\n")
		b.WriteString("  test.reporters = withReporter(test.reporters)\n")
		b.WriteString("  const merged = Object.assign({}, user, { test })\n")
		b.WriteString("  if (!merged.root) merged.root = process.env.SKIPTRACE_VITEST_CWD\n")
		b.WriteString("  return merged\n")
		b.WriteString("}\n")
	} else {
		b.WriteString("export default async () => ({\n")
		b.WriteString("  root: process.env.SKIPTRACE_VITEST_CWD,\n")
		b.WriteString("  test: { reporters: withReporter(undefined) },\n")
		b.WriteString("})\n")
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// jsImportPath quotes a path for an ESM import specifier.
// A path that strconv cannot quote as a single JS string stays unused.
func jsImportPath(path string) (string, bool) {
	if path == "" || strings.ContainsAny(path, "\r\n") {
		return "", false
	}
	quoted := strconv.Quote(path)
	if !strings.HasPrefix(quoted, `"`) || strings.Contains(quoted, "`") {
		return "", false
	}
	return quoted, true
}
