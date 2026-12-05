package jest

import (
	"encoding/json"
	"fmt"
)

// hookSource is the CommonJS setup file appended to setupFilesAfterEnv.
//
// reportDir and repoRoot are JSON strings, quotes included, so a path cannot
// break out of the literal. The file patches three loaders:
//
//   - Jest's Runtime.prototype.requireModule. Project require() does not go
//     through Node's Module.prototype.require. Jest loads the test inside its
//     own runtime, and a setup file's require('module') is a mock whose
//     createRequire would wrap a second copy. The mock's parent is Node's
//     Module, which is the runtime the worker is already using.
//   - Module.prototype.require, for a require that does escape to Node.
//   - fs.readFileSync, fs.readFile, fs.promises.readFile, and
//     createReadStream, which are the reads a test calls itself. Jest's
//     loader keeps its own binding of graceful-fs from before this file runs,
//     so those reads are visible through requireModule instead.
//
// expect.getState().testPath is set before setupFilesAfterEnv, but the expect
// binding closed over by the first test file keeps that first path. The
// runtime instance's _testPath is the file that instance is executing, so
// that is the path recorded for a require. A read taken before any test path
// is known is left out of the map. The engine then attaches it to every test
// file that ran.
func hookSource(reportDir, repoRoot string) string {
	return fmt.Sprintf(hookJS, jsonString(reportDir), jsonString(repoRoot))
}

func jsonString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}

const hookJS = `'use strict';
var fs = require('fs');
var path = require('path');
var loadedModule = require('module');

var reportDir = %s;
var repoRoot = %s;

function nodeModuleCtor(loaded) {
  if (!loaded) return null;
  var parent = Object.getPrototypeOf(loaded);
  if (parent && typeof parent.createRequire === 'function' && parent.createRequire !== loaded.createRequire) {
    return parent;
  }
  if (typeof loaded.createRequire === 'function') return loaded;
  return null;
}

function slashRel(from, to) {
  if (typeof to !== 'string' || !path.isAbsolute(to)) return null;
  var rel = path.relative(from, to);
  if (!rel || rel === '..' || rel.indexOf('..' + path.sep) === 0 || path.isAbsolute(rel)) return null;
  return rel.split(path.sep).join('/');
}

function install() {
  var RealModule = nodeModuleCtor(loadedModule);
  if (!RealModule) return;
  var nodeRequire = RealModule.createRequire(path.join(process.cwd(), 'package.json'));
  var exp = nodeRequire('jest-runtime');
  var Runtime = exp && exp.default && !exp.prototype ? exp.default : exp;
  if (!Runtime || !Runtime.prototype || typeof Runtime.prototype.requireModule !== 'function') return;
  if (Runtime.__skiptrace) {
    registerFlush(Runtime.__skiptrace.flush);
    return;
  }
  var state = { byFile: Object.create(null), noting: false };
  Runtime.__skiptrace = state;

  function currentTestPath(runtime) {
    if (runtime && typeof runtime._testPath === 'string' && runtime._testPath) return runtime._testPath;
    if (state.currentTest) return state.currentTest;
    try {
      var st = expect.getState();
      if (st && typeof st.testPath === 'string' && st.testPath) return st.testPath;
    } catch (e) {}
    return null;
  }

  function note(abs, runtime) {
    if (state.noting || typeof abs !== 'string' || !abs) return;
    state.noting = true;
    try {
      var file = abs;
      // fs.readFileSync often gets a cwd-relative path. Module paths are
      // already absolute. A path outside the repository is omitted.
      if (!path.isAbsolute(file)) file = path.resolve(process.cwd(), file);
      var tp = currentTestPath(runtime);
      if (!tp) return;
      var key = slashRel(process.cwd(), tp);
      var rel = slashRel(repoRoot, file);
      if (!key || !rel) return;
      var bucket = state.byFile[key] || (state.byFile[key] = Object.create(null));
      bucket[rel] = true;
    } finally {
      state.noting = false;
    }
  }

  var origReq = Runtime.prototype.requireModule;
  function wrappedReq(from, moduleName) {
    if (typeof this._testPath === 'string' && this._testPath) state.currentTest = this._testPath;
    var result = origReq.apply(this, arguments);
    try {
      var resolved = typeof this._resolveCjsModule === 'function' ? this._resolveCjsModule(from, moduleName) : null;
      note(resolved, this);
    } catch (e) {}
    return result;
  }
  wrappedReq.__skiptrace = true;
  Runtime.prototype.requireModule = wrappedReq;

  function wrapFs(obj, name) {
    if (!obj || typeof obj[name] !== 'function' || obj[name].__skiptrace) return;
    var orig = obj[name];
    function wrapped(p) {
      try {
        if (typeof p === 'string') note(p, null);
      } catch (e) {}
      return orig.apply(this, arguments);
    }
    wrapped.__skiptrace = true;
    obj[name] = wrapped;
  }
  try {
    wrapFs(fs, 'readFileSync');
    wrapFs(fs, 'readFile');
    wrapFs(fs, 'createReadStream');
    if (fs.promises) wrapFs(fs.promises, 'readFile');
    var realFs = nodeRequire('fs');
    if (realFs && realFs !== fs) {
      wrapFs(realFs, 'readFileSync');
      wrapFs(realFs, 'readFile');
      wrapFs(realFs, 'createReadStream');
      if (realFs.promises) wrapFs(realFs.promises, 'readFile');
    }
    var gfs = nodeRequire('graceful-fs');
    wrapFs(gfs, 'readFileSync');
    wrapFs(gfs, 'readFile');
    wrapFs(gfs, 'createReadStream');
    if (gfs && gfs.promises) wrapFs(gfs.promises, 'readFile');
  } catch (e) {}

  if (RealModule.prototype && typeof RealModule.prototype.require === 'function' && !RealModule.prototype.require.__skiptrace) {
    var origMod = RealModule.prototype.require;
    function wrappedMod(id) {
      var result = origMod.apply(this, arguments);
      try { note(RealModule._resolveFilename(id, this), null); } catch (e2) {}
      return result;
    }
    wrappedMod.__skiptrace = true;
    RealModule.prototype.require = wrappedMod;
  }

  function flush() {
    var files = {};
    var keys = Object.keys(state.byFile);
    for (var i = 0; i < keys.length; i++) {
      files[keys[i]] = Object.keys(state.byFile[keys[i]]).sort();
    }
    var realProcess = nodeRequire('process');
    var out = { v: 1, cwd: process.cwd(), files: files };
    fs.mkdirSync(reportDir, { recursive: true });
    fs.writeFileSync(path.join(reportDir, 'w-' + realProcess.pid + '.json'), JSON.stringify(out));
  }
  state.flush = flush;
  try {
    var realProcess = nodeRequire('process');
    if (!realProcess.__skiptraceJestFlush) {
      realProcess.__skiptraceJestFlush = true;
      realProcess.on('exit', function () { try { flush(); } catch (e) {} });
    }
  } catch (e) {}
  registerFlush(flush);
}

function registerFlush(fn) {
  var after = null;
  try { if (typeof afterAll === 'function') after = afterAll; } catch (e) {}
  if (typeof after !== 'function') {
    try { after = require('@jest/globals').afterAll; } catch (e) {}
  }
  if (typeof after === 'function') after(function () { try { fn(); } catch (e) {} });
}

try { install(); } catch (e) {}
`
