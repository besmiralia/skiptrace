//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func observeAndRunPlatform(argv []string, repo string) ([]string, int) {
	if len(argv) == 0 {
		return nil, 2
	}
	if os.Getenv("SKIPTRACE_OBSERVER_FORCE_INCOMPLETE") == "1" {
		return emitIncompleteRun(argv)
	}

	fr := linuxFanotifyObserve(argv, repo)
	var lines []string
	if !fr.Complete {
		lines = append(lines, "incomplete "+fr.Reason)
	}
	for _, e := range fr.Events {
		if e.Dir {
			lines = append(lines, "dir "+e.Path)
		} else {
			lines = append(lines, "open "+e.Path)
		}
	}
	return lines, fr.ExitCode
}

func emitIncompleteRun(argv []string) ([]string, int) {
	c := exec.Command(argv[0], argv[1:]...)
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	err := c.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	return []string{"incomplete forced"}, code
}

func fanotifyRun(argv []string, repo string) ([]string, int, bool) {
	fr := linuxFanotifyObserve(argv, repo)
	var out []string
	absRepo, _ := filepath.Abs(repo)
	for _, e := range fr.Events {
		p := e.Path
		if strings.HasPrefix(p, absRepo) {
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