// Package strategy is the contract a language implements to split test commands.
//
// The factory in internal/expand chooses one strategy per command. A new
// language does not edit the runner. It implements Strategy and is passed to
// the factory.
package strategy

import (
	"context"

	"github.com/besmiralia/skiptrace/internal/model"
)

// Strategy expands test commands for one language.
//
// Applies is the ownership check. It looks at argv only. It does not walk
// the filesystem and it does not start a process. The first strategy whose
// Applies is true owns the command, even when Expand then leaves it unchanged.
//
// Expand returns the original command when the selection is already one unit,
// fewer than two units exist, a flag is not understood, or discovery is
// incomplete. That is fail-open: the tests still run. Return a non-nil error
// only when ctx is done.
//
// Copy Lang. Do not set ForceRun. Name children with cmdsplit.ChildName and
// sort them with cmdsplit.Sort. Keep Cwd unchanged unless the unit has to run
// in another directory inside the repository.
type Strategy interface {
	// ID is the language name used when listing the factory ("go", "python").
	ID() string
	Applies(argv []string) bool
	Expand(ctx context.Context, repoRoot string, cmd model.Command) ([]model.Command, error)
}

// FileSelector runs many test files in one process and records which files
// each test file loaded. Expand returns the original command. The engine
// calls Select, runs one process, and then Collect.
//
// Applies may read package.json when argv is an npm, pnpm, or yarn test
// script, and only to see whether that script is this selector's runner.
// It still does not start a process. A missing or unreadable package.json
// makes Applies false so another strategy can own the command.
type FileSelector interface {
	Strategy
	// Select prepares one process. ok is false when this command stays whole:
	// fewer than two test files, a flag that shares one output, watch mode,
	// or a config the selector does not understand. Return a non-nil error
	// only when ctx is done. The engine treats any other error as ok false.
	Select(ctx context.Context, repoRoot string, cmd model.Command) (FileRun, bool, error)
	// Collect reads the report the process wrote. The map key is the test
	// file path relative to the command working directory, forward slashes,
	// matching FileRun.Files. ok is false when the report is missing or
	// unusable. The engine then stores no passing per-file records.
	Collect(reportPath string) (map[string]FileFacts, bool)
}

// FileRun is one process that can execute a subset of its test files.
type FileRun struct {
	// Files is every test file the full command would run, relative to the
	// command working directory, forward slashes, sorted, and unique.
	Files []string
	// ReportPath is absolute. The process writes it. An empty path means
	// Collect is not called.
	ReportPath string
	// Env is appended to the child environment as KEY=VALUE entries.
	Env []string
	// Argv returns the argv that runs exactly these files in one process.
	// files is a non-empty subset of Files. The original command argv stays
	// the record key. A nil func makes the engine run the command as written.
	Argv func(files []string) []string
}

// FileFacts is what one test file loaded, and how it finished when the
// report says so.
type FileFacts struct {
	// Paths are repository-relative, forward slashes, without a repo: prefix.
	// Absolute paths inside the repository are accepted and normalized.
	Paths []string
	// Passed is used when StatusKnown is true. Otherwise the process exit
	// code is the status of every file that ran.
	Passed      bool
	StatusKnown bool
}
