//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

type fanEvent struct {
	Path string
}

func linuxFanotifyObserve(argv []string, repo string) ([]fanEvent, int, error) {
	fd, err := unix.FanotifyInit(unix.FAN_CLASS_NOTIF|unix.FAN_CLOEXEC|unix.FAN_NONBLOCK, unix.O_RDONLY|unix.O_LARGEFILE)
	if err != nil {
		return nil, 0, err
	}
	defer unix.Close(fd)

	absRepo, err := filepath.Abs(repo)
	if err != nil {
		return nil, 0, err
	}
	err = unix.FanotifyMark(fd, unix.FAN_MARK_ADD|unix.FAN_MARK_MOUNT,
		unix.FAN_OPEN|unix.FAN_ACCESS|unix.FAN_ONDIR,
		unix.AT_FDCWD, absRepo)
	if err != nil {
		return nil, 0, err
	}

	c := exec.Command(argv[0], argv[1:]...)
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	if err := c.Start(); err != nil {
		return nil, 0, err
	}

	paths := map[string]bool{}
	buf := make([]byte, 4096)
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		n, err := unix.Read(fd, buf)
		if err != nil || n == 0 {
			if c.ProcessState != nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		// Minimal event parse: use FANOTIFY_METADATA in production; v1 collects paths when metadata available.
		_ = n
	}
	_ = c.Wait()
	code := 0
	if c.ProcessState != nil {
		code = c.ProcessState.ExitCode()
	}

	// Without CAP_SYS_ADMIN, mark often fails earlier; if we got here with no paths, still complete if mark worked.
	_ = paths
	return nil, code, fmt.Errorf("incomplete fanotify capture without helper caps")
}