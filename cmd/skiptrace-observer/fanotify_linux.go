//go:build linux

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

type fanEvent struct {
	Path string
	Dir  bool
}

type fanResult struct {
	Events   []fanEvent
	ExitCode int
	Complete bool
	Reason   string
}

func linuxFanotifyObserve(argv []string, repo string) fanResult {
	res := fanResult{Complete: true, ExitCode: 0}
	absRepo, err := filepath.Abs(repo)
	if err != nil {
		return fanResult{Complete: false, Reason: "repo_path", ExitCode: 1}
	}

	initFlags := uint(unix.FAN_CLASS_NOTIF | unix.FAN_CLOEXEC | unix.FAN_NONBLOCK | unix.FAN_UNLIMITED_QUEUE)
	fd, err := unix.FanotifyInit(initFlags, unix.O_RDONLY|unix.O_LARGEFILE|unix.O_CLOEXEC)
	if err != nil {
		initFlags &^= uint(unix.FAN_UNLIMITED_QUEUE)
		fd, err = unix.FanotifyInit(initFlags, unix.O_RDONLY|unix.O_LARGEFILE|unix.O_CLOEXEC)
	}
	if err != nil {
		return runChildIncomplete(argv, res, "fanotify_init")
	}
	defer unix.Close(fd)

	markMask := uint64(unix.FAN_OPEN | unix.FAN_ACCESS | unix.FAN_OPEN_EXEC)
	if err := unix.FanotifyMark(fd, unix.FAN_MARK_ADD|unix.FAN_MARK_MOUNT, markMask|unix.FAN_ONDIR, unix.AT_FDCWD, absRepo); err != nil {
		return runChildIncomplete(argv, res, "fanotify_mark")
	}

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fanResult{Complete: false, Reason: "child_start", ExitCode: 1}
	}

	var mu sync.Mutex
	events := map[string]fanEvent{}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()

	buf := make([]byte, 24*1024)
	for {
		select {
		case <-done:
			if drainFanotify(fd, buf, events) {
				res.Complete = false
				res.Reason = "overflow"
			}
			goto finish
		default:
		}
		n, err := unix.Read(fd, buf)
		if err != nil {
			if errors.Is(err, syscall.EAGAIN) {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			res.Complete = false
			res.Reason = "read_error"
			break
		}
		if n == 0 {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		if overflow := parseFanotifyBuf(buf[:n], events); overflow {
			res.Complete = false
			res.Reason = "overflow"
		}
		mu.Unlock()
		_ = mu
	}

finish:
	code := 0
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	res.ExitCode = code
	res.Events = make([]fanEvent, 0, len(events))
	for _, e := range events {
		res.Events = append(res.Events, e)
	}
	if len(res.Events) == 0 && res.Complete {
		res.Complete = false
		if res.Reason == "" {
			res.Reason = "no_events"
		}
	}
	return res
}

func runChildIncomplete(argv []string, res fanResult, reason string) fanResult {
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
	return fanResult{ExitCode: code, Complete: false, Reason: reason}
}

func drainFanotify(fd int, buf []byte, events map[string]fanEvent) (overflow bool) {
	for {
		n, err := unix.Read(fd, buf)
		if err != nil || n == 0 {
			break
		}
		if parseFanotifyBuf(buf[:n], events) {
			overflow = true
		}
	}
	return overflow
}

func parseFanotifyBuf(data []byte, events map[string]fanEvent) (overflow bool) {
	const metaSize = int(unsafe.Sizeof(unix.FanotifyEventMetadata{}))
	for len(data) >= metaSize {
		meta := (*unix.FanotifyEventMetadata)(unsafe.Pointer(&data[0]))
		if meta.Event_len < uint32(metaSize) {
			return true
		}
		if meta.Mask&unix.FAN_Q_OVERFLOW != 0 {
			overflow = true
		}
		if meta.Fd >= 0 {
			link := fmt.Sprintf("/proc/self/fd/%d", meta.Fd)
			path, err := os.Readlink(link)
			_ = unix.Close(int(meta.Fd))
			if err != nil {
				return true
			}
			isDir := meta.Mask&unix.FAN_ONDIR != 0 || meta.Mask&unix.FAN_ACCESS != 0 && meta.Mask&unix.FAN_OPEN == 0
			if meta.Mask&(unix.FAN_OPEN|unix.FAN_ACCESS|unix.FAN_OPEN_EXEC) != 0 {
				events[path] = fanEvent{Path: path, Dir: isDir}
			}
		}
		data = data[meta.Event_len:]
	}
	return overflow
}

// unused guard for big endian
var _ = binary.LittleEndian