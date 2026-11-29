//go:build linux

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func observeAndRunPlatform(argv []string, repo string) ([]string, int) {
	if len(argv) == 0 {
		return nil, 2
	}
	// When FANOTIFY build is unavailable (no caps), run child and report incomplete via empty events.
	if os.Getenv("SKIPTRACE_OBSERVER_FORCE_INCOMPLETE") == "1" {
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
		return nil, code
	}

	events, code, ok := fanotifyRun(argv, repo)
	if !ok {
		c := exec.Command(argv[0], argv[1:]...)
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		err := c.Run()
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				code = 1
			}
		}
		return events, code
	}
	return events, code
}

func fanotifyRun(argv []string, repo string) ([]string, int, bool) {
	// Try fanotify via golang.org/x/sys/unix; fall back if init fails.
	events, code, err := linuxFanotifyObserve(argv, repo)
	if err != nil {
		return nil, 0, false
	}
	var out []string
	absRepo, _ := filepath.Abs(repo)
	for _, e := range events {
		if strings.HasPrefix(e.Path, absRepo) {
			rel, _ := filepath.Rel(absRepo, e.Path)
			out = append(out, "open "+rel)
		}
	}
	return out, code, true
}