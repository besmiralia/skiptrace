//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func observeAndRunPlatform(argv []string, repo string) (childStdout, childStderr []byte, eventLines []string, exitCode int) {
	if len(argv) == 0 {
		return nil, nil, nil, 2
	}
	if os.Getenv("SKIPTRACE_OBSERVER_FORCE_INCOMPLETE") == "1" {
		out, errb, lines, code := emitIncompleteRun(argv)
		return out, errb, lines, code
	}

	fr := linuxFanotifyObserve(argv, repo)
	var lines []string
	if !fr.Complete {
		lines = append(lines, stEvent("incomplete "+fr.Reason))
	}
	absRepo, _ := filepath.Abs(repo)
	for _, e := range fr.Events {
		p := e.Path
		if rel, err := filepath.Rel(absRepo, p); err == nil && rel != "" && rel != "." {
			p = rel
		}
		if e.Dir {
			lines = append(lines, stEvent("dir "+p))
		} else {
			lines = append(lines, stEvent("open "+p))
		}
	}
	return fr.ChildStdout, fr.ChildStderr, lines, fr.ExitCode
}

func emitIncompleteRun(argv []string) (stdout, stderr []byte, events []string, code int) {
	out, errb, code, err := runChildPipes(argv)
	if err != nil && code == 0 {
		code = 1
	}
	return out, errb, []string{stEvent("incomplete forced")}, code
}

func fanotifyRun(argv []string, repo string) ([]string, int, bool) {
	fr := linuxFanotifyObserve(argv, repo)
	var out []string
	absRepo, _ := filepath.Abs(repo)
	for _, e := range fr.Events {
		p := e.Path
		if pathWithinRepo(p, absRepo) {
			if rel, err := filepath.Rel(absRepo, p); err == nil {
				p = rel
			}
		}
		if e.Dir {
			out = append(out, "dir "+p)
		} else {
			out = append(out, "open "+p)
		}
	}
	if !fr.Complete {
		out = append(out, "incomplete "+fr.Reason)
		return out, fr.ExitCode, true
	}
	return out, fr.ExitCode, len(fr.Events) > 0
}

// silence unused
var _ = fmt.Sprintf
