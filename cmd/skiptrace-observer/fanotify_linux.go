//go:build linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	Events      []fanEvent
	ChildStdout []byte
	ChildStderr []byte
	ExitCode    int
	Complete    bool
	Reason      string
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
		return runChildIncomplete(argv, "fanotify_init")
	}
	defer unix.Close(fd)

	if err := markRepoTree(fd, absRepo); err != nil {
		return runChildIncomplete(argv, "fanotify_mark")
	}

	stdoutPipe, stdoutW, err := os.Pipe()
	if err != nil {
		return runChildIncomplete(argv, "pipe")
	}
	stderrPipe, stderrW, err := os.Pipe()
	if err != nil {
		return runChildIncomplete(argv, "pipe")
	}

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW
	if err := cmd.Start(); err != nil {
		return fanResult{Complete: false, Reason: "child_start", ExitCode: 1}
	}
	_ = stdoutW.Close()
	_ = stderrW.Close()

	childRoot := cmd.Process.Pid
	events := map[string]fanEvent{}
	done := make(chan struct{})
	var childStdout, childStderr bytes.Buffer
	go func() {
		io.Copy(&childStdout, stdoutPipe)
	}()
	go func() {
		io.Copy(&childStderr, stderrPipe)
	}()
	go func() {
		_ = cmd.Wait()
		close(done)
	}()

	buf := make([]byte, 24*1024)
	for {
		select {
		case <-done:
			if ov := drainFanotify(fd, buf, events, childRoot, absRepo); ov {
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
		if ov, fail := parseFanotifyBuf(buf[:n], events, childRoot, absRepo); fail {
			res.Complete = false
			if res.Reason == "" {
				res.Reason = "readlink"
			}
		} else if ov {
			res.Complete = false
			res.Reason = "overflow"
		}
	}

finish:
	code := 0
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	res.ExitCode = code
	res.ChildStdout = childStdout.Bytes()
	res.ChildStderr = childStderr.Bytes()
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

func runChildIncomplete(argv []string, reason string) fanResult {
	stdoutPipe, stdoutW, _ := os.Pipe()
	stderrPipe, stderrW, _ := os.Pipe()
	c := exec.Command(argv[0], argv[1:]...)
	c.Stdout = stdoutW
	c.Stderr = stderrW
	err := c.Run()
	_ = stdoutW.Close()
	_ = stderrW.Close()
	var out, errb bytes.Buffer
	_, _ = io.Copy(&out, stdoutPipe)
	_, _ = io.Copy(&errb, stderrPipe)
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	return fanResult{ExitCode: code, Complete: false, Reason: reason, ChildStdout: out.Bytes(), ChildStderr: errb.Bytes()}
}

func markRepoTree(fd int, absRepo string) error {
	mask := uint64(unix.FAN_OPEN | unix.FAN_ACCESS | unix.FAN_OPEN_EXEC | unix.FAN_ONDIR)
	return filepath.Walk(absRepo, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		m := mask
		if info.IsDir() {
			m |= unix.FAN_ONDIR
		}
		if err := unix.FanotifyMark(fd, unix.FAN_MARK_ADD, m, unix.AT_FDCWD, path); err != nil {
			return err
		}
		return nil
	})
}

func drainFanotify(fd int, buf []byte, events map[string]fanEvent, childRoot int, absRepo string) (overflow bool) {
	for {
		n, err := unix.Read(fd, buf)
		if err != nil || n == 0 {
			break
		}
		ov, fail := parseFanotifyBuf(buf[:n], events, childRoot, absRepo)
		if fail {
			return true
		}
		if ov {
			overflow = true
		}
	}
	return overflow
}

func parseFanotifyBuf(data []byte, events map[string]fanEvent, childRoot int, absRepo string) (overflow, fail bool) {
	const metaSize = int(unsafe.Sizeof(unix.FanotifyEventMetadata{}))
	for len(data) >= metaSize {
		meta := (*unix.FanotifyEventMetadata)(unsafe.Pointer(&data[0]))
		if meta.Event_len < uint32(metaSize) {
			return true, true
		}
		if meta.Mask&unix.FAN_Q_OVERFLOW != 0 {
			overflow = true
		}
		if meta.Fd >= 0 {
			if !pidInChildTree(int(meta.Pid), childRoot) {
				_ = unix.Close(int(meta.Fd))
				data = data[meta.Event_len:]
				continue
			}
			link := fmt.Sprintf("/proc/self/fd/%d", meta.Fd)
			path, err := os.Readlink(link)
			_ = unix.Close(int(meta.Fd))
			if err != nil {
				return overflow, true
			}
			if !strings.HasPrefix(filepath.Clean(path), filepath.Clean(absRepo)) {
				data = data[meta.Event_len:]
				continue
			}
			isDir := meta.Mask&unix.FAN_ONDIR != 0
			if meta.Mask&(unix.FAN_OPEN|unix.FAN_ACCESS|unix.FAN_OPEN_EXEC) != 0 {
				events[path] = fanEvent{Path: path, Dir: isDir}
			}
		}
		data = data[meta.Event_len:]
	}
	return overflow, false
}

func pidInChildTree(pid, root int) bool {
	if pid <= 0 {
		return false
	}
	for i := 0; i < 64 && pid > 0; i++ {
		if pid == root {
			return true
		}
		pid = parentPID(pid)
	}
	return false
}

func parentPID(pid int) int {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(b))
	if len(fields) < 4 {
		return 0
	}
	ppid, _ := strconvAtoi(fields[3])
	return ppid
}

func strconvAtoi(s string) (int, error) {
	var n int
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("bad")
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}