//go:build linux

package main

import (
	"fmt"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func probeFanotify(repo string) error {
	abs, err := filepath.Abs(repo)
	if err != nil {
		return err
	}
	initFlags := uint(unix.FAN_CLASS_NOTIF | unix.FAN_CLOEXEC | unix.FAN_NONBLOCK)
	fd, err := unix.FanotifyInit(initFlags, unix.O_RDONLY|unix.O_CLOEXEC)
	if err != nil {
		return fmt.Errorf("fanotify_init: %w", err)
	}
	defer unix.Close(fd)
	mask := uint64(unix.FAN_OPEN | unix.FAN_ACCESS | unix.FAN_ONDIR)
	if err := unix.FanotifyMark(fd, unix.FAN_MARK_ADD, mask, unix.AT_FDCWD, abs); err != nil {
		return fmt.Errorf("fanotify_mark: %w", err)
	}
	return nil
}
