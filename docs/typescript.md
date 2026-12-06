# TypeScript

TypeScript tests run on Node. A `node --test` command with two or more files becomes one command per file. npm, pnpm, and yarn scripts that run `node --test` split the same way. A script that runs every workspace becomes one command per workspace. Jest and Vitest stay one process and run only the test files whose inputs changed.

On Node 24, `node --test` strips types and opens the `.ts` source. An edit to that file reruns the command. Type stripping drops `import type` and does not open that module. Put `tsc --noEmit` in the same argv when a type-only change must rerun the command. When the tests run JavaScript that `tsc` emitted, keep `tsc` in that argv too, and list the emit directory in `outputs` (for example `dist/**`).

```json
{
  "commands": [
    {
      "name": "ts/unit",
      "argv": ["node", "--test", "test/app.test.ts", "test/billing.test.ts"],
      "cwd": "."
    }
  ]
}
```

The name gains the file path: `ts/unit` and `test/app.test.ts` become `ts/unit/test/app.test.ts`. One file stays one command.

File patterns are `*.test.ts`, `*-test.ts`, `*_test.ts`, `test-*.ts`, `test.ts`, and files under `test/`, including `.cts` and `.mts`. The same shapes for `.js`, `.cjs`, and `.mjs` are included too. Pass `--no-strip-types` (Node 24) or `--no-experimental-strip-types` to leave `.ts` files out. `node_modules` and dot directories are not walked. A directory positional is not expanded: Node runs that argument as a file. Pass a glob or the files. A glob positional is expanded.

`--watch`, coverage, `--test-shard`, and `--test-reporter-destination` leave the command whole.

## Package scripts and workspaces

`npm test`, `pnpm test`, and `yarn test` whose `scripts.test` is a `node --test` command are split the same way. The child argv is `node --test <file>`, so the script's own paths are not appended. The `package.json` that is read is the one in the command's `cwd`.

```json
{
  "commands": [
    {
      "name": "ts/orders",
      "argv": ["npm", "test"],
      "cwd": "orders"
    },
    {
      "name": "ts/billing",
      "argv": ["pnpm", "test"],
      "cwd": "billing"
    }
  ]
}
```

`yarn test` is the same shape. Yarn Classic (1.x) and Yarn Berry (2 and later) both run the script in a child process, and that child stays in the trace. A package-manager daemon that keeps running after the traced command exits is outside the trace.

A command that runs every workspace becomes one command per workspace that has a test script:

- `npm test --workspaces`
- `pnpm -r test`
- `yarn workspaces foreach test`

Workspaces come from `package.json` `workspaces` or from `pnpm-workspace.yaml` `packages`. A glob or YAML shape this parser does not understand leaves the command whole. Yarn options outside the supported global flags keep the command whole, including options written with `=`. One workspace stays as written.

Use a one-shot script. A watch process keeps reading after the command skiptrace is tracing has finished.

## Jest and Vitest

`vitest run`, `vitest --run`, and `jest` stay one process, including an `npm test` / `pnpm test` / `yarn test` script that is exactly that command. skiptrace records the files each test file loaded. The next run is one invocation of the test files whose inputs changed.

Each test file is its own line and its own record. `web` and `src/a.test.ts` become `web/src/a.test.ts`. The record is stored under the original argv, so a different subset still matches. One process exit is shared. The summary counts that process duration once.

```text
SKIP web/src/a.test.ts (matched)
PASS web/src/b.test.ts
```

A file runs when it has no complete passing record, when a recorded input changed, when it failed inside the recent history, or when you use `record`. A file with no report entry is not stored and runs next time. Files the watcher opened and no test file's report claimed are inputs of every test file that ran.

Jest and Vitest erase type-only imports before they load the module. `tsc` stays its own command when a type-only edit must rerun those tests. The runner config the process actually loads is an input, because the process opens it.

These stay one command, and the original argv runs:

- Watch mode, coverage, sharding, a browser project, and a typecheck project.
- A package script joined by a shell operator (`&&`, `|`, `;`, a backtick, or `$`).
- Workspace fanout (`npm test --workspaces`, `pnpm -r test`, `yarn workspaces foreach test`).
- A config or flag the selector does not understand, or a test-file list that fails.
- Fewer than two test files.
- Jest with native ESM (`extensionsToTreatAsEsm`).

Vitest 3 is the oldest release this selection supports. The module graph of that one process attributes an imported module to each test file that imported it, including dynamic imports that ran. Files read with `fs` are not in that graph. The watcher supplies them, and they are attached to every test file that ran.

Jest's `--onlyChanged` graph is not the skip decision. A setup file in the worker records the modules and files that test file loads. Several workers write separate report files and skiptrace unions them. A hook that does not load leaves the command whole.

The `package.json` that is read is the one in the command's `cwd`, so an entry with `cwd` `apps/web` selects that package's script. The runner binary is `node_modules/.bin/<runner>` in that package or in a parent directory up to the repository root. pnpm hoists it to the workspace root. A missing binary leaves the command whole.

## What reruns the test

Files the test opens under `node_modules` are inputs. Leave that directory out of `ignore` and `outputs`. `package.json`, `package-lock.json`, `pnpm-lock.yaml`, and `yarn.lock` at the repository root are inputs of every command when those files exist, including a command that never opens the lockfile. Yarn Classic and Yarn Berry both use `yarn.lock`.

Vite and Vitest cache directories (`.vite` and `.vite-temp`) are always outputs, including when a config sets its own `outputs` list. A cache directory created during the command is left out of the parent directory listing, so the next run can skip without those directories existing yet.

## Names after the split

`always_skip` of the parent name skips that entry before it is split. `always_run` of the parent runs every file or workspace it expands to, except one whose own name matches `always_skip`. After the split, match the names in the output (`ts/unit/test/app.test.ts`, `web/src/a.test.ts`).
