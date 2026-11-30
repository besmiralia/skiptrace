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

	dirs, err := markRepoTree(fd, absRepo)
	if err != nil {
		return runChildIncomplete(argv, "fanotify_mark")
	}
	marked := make(map[dirID]struct{}, len(dirs))
	for _, d := range dirs {
		marked[d.id] = struct{}{}
	}
	// inotify sees a directory that appears after the walk, including one
	// that is removed before we look again. fanotify inode marks do not.
	inoFd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return runChildIncomplete(argv, "inotify_init")
	}
	defer unix.Close(inoFd)
	wdPath, err := watchNewDirectories(inoFd, dirs)
	if err != nil {
		return runChildIncomplete(argv, "inotify_watch")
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
		io.Copy(io.MultiWriter(&childStdout, os.Stdout), stdoutPipe)
	}()
	go func() {
		io.Copy(io.MultiWriter(&childStderr, os.Stderr), stderrPipe)
	}()
	go func() {
		_ = cmd.Wait()
		close(done)
	}()

	buf := make([]byte, 24*1024)
	inoBuf := make([]byte, 64*1024)
	note := func(why string) {
		if why == "" {
			return
		}
		res.Complete = false
		if res.Reason == "" {
			res.Reason = why
		}
	}
	for {
		select {
		case <-done:
			goto finish
		default:
		}
		fanN, fanErr := unix.Read(fd, buf)
		if fanErr != nil {
			if !errors.Is(fanErr, syscall.EAGAIN) {
				note("read_error")
				break
			}
		} else if fanN > 0 {
			if ov, why := parseFanotifyBuf(buf[:fanN], events, childRoot, absRepo); why != "" {
				note(why)
			} else if ov {
				note("overflow")
			}
		}
		inoN, inoErr := unix.Read(inoFd, inoBuf)
		if inoErr != nil {
			if !errors.Is(inoErr, syscall.EAGAIN) {
				note("inotify_read")
				break
			}
		} else if inoN > 0 {
			note(parseInotify(inoBuf[:inoN], wdPath, marked))
		}
		if (fanErr != nil || fanN == 0) && (inoErr != nil || inoN == 0) {
			time.Sleep(5 * time.Millisecond)
		}
	}

finish:
	note(drainFanotify(fd, buf, events, childRoot, absRepo))
	note(drainInotify(inoFd, inoBuf, wdPath, marked))
	// A directory still on disk that we never marked is the same hole when
	// the create event was lost. Notification marks cannot prove that every
	// open under it was seen, so this stays incomplete even if we notice it.
	note(unmarkedDirectory(absRepo, marked))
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
	out, errb, code, err := runChildPipes(argv)
	if err != nil {
		return fanResult{ExitCode: code, Complete: false, Reason: reason}
	}
	return fanResult{ExitCode: code, Complete: false, Reason: reason, ChildStdout: out, ChildStderr: errb}
}

// runChildPipes starts the child and copies stdout/stderr concurrently.
// Copying only after Wait deadlocks once the child fills the pipe (~64KiB).
func runChildPipes(argv []string) (stdout, stderr []byte, code int, err error) {
	if len(argv) == 0 {
		return nil, nil, 1, fmt.Errorf("no argv")
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return nil, nil, 1, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		stdoutR.Close()
		stdoutW.Close()
		return nil, nil, 1, err
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Stdout = stdoutW
	c.Stderr = stderrW
	if err := c.Start(); err != nil {
		stdoutW.Close()
		stderrW.Close()
		stdoutR.Close()
		stderrR.Close()
		return nil, nil, 1, err
	}
	_ = stdoutW.Close()
	_ = stderrW.Close()
	var outB, errB bytes.Buffer
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(io.MultiWriter(&outB, os.Stdout), stdoutR)
		_ = stdoutR.Close()
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(io.MultiWriter(&errB, os.Stderr), stderrR)
		_ = stderrR.Close()
	}()
	waitErr := c.Wait()
	wg.Wait()
	code = 0
	if waitErr != nil {
		if ee, ok := waitErr.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	return outB.Bytes(), errB.Bytes(), code, nil
}

// fanotifyMarkFlags stays on inode marks. FAN_MARK_MOUNT is not v1.
func fanotifyMarkFlags() uint {
	return unix.FAN_MARK_ADD
}

// fanotifyMarkMask includes FAN_EVENT_ON_CHILD for directories so a file
// created after markRepoTree's walk is still reported. That bit covers
// immediate children only. A directory created during the run is not marked,
// and opens inside it (or inside a nested new directory) are invisible.
// FAN_MARK_MOUNT is not used. A late mark cannot prove those opens were
// seen, because this group is notification-class and does not block the child.
func fanotifyMarkMask(isDir bool) uint64 {
	m := uint64(unix.FAN_OPEN | unix.FAN_ACCESS | unix.FAN_OPEN_EXEC | unix.FAN_ONDIR)
	if isDir {
		m |= unix.FAN_EVENT_ON_CHILD
	}
	return m
}

type dirID struct {
	dev uint64
	ino uint64
}

type markedDir struct {
	path string
	id   dirID
}

func markRepoTree(fd int, absRepo string) ([]markedDir, error) {
	var dirs []markedDir
	err := filepath.Walk(absRepo, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if err := unix.FanotifyMark(fd, fanotifyMarkFlags(), fanotifyMarkMask(info.IsDir()), unix.AT_FDCWD, path); err != nil {
			return err
		}
		if !info.IsDir() {
			return nil
		}
		id, err := dirIDOf(path)
		if err != nil {
			return err
		}
		dirs = append(dirs, markedDir{path: path, id: id})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return dirs, nil
}

func dirIDOf(path string) (dirID, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return dirID{}, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return dirID{}, fmt.Errorf("not a directory")
	}
	return dirID{dev: st.Dev, ino: st.Ino}, nil
}

func watchNewDirectories(fd int, dirs []markedDir) (map[int32]string, error) {
	wdPath := make(map[int32]string, len(dirs))
	const mask = uint32(unix.IN_CREATE | unix.IN_MOVED_TO | unix.IN_ONLYDIR)
	for _, d := range dirs {
		wd, err := unix.InotifyAddWatch(fd, d.path, mask)
		if err != nil {
			return nil, err
		}
		wdPath[int32(wd)] = d.path
	}
	return wdPath, nil
}

func drainInotify(fd int, buf []byte, wdPath map[int32]string, marked map[dirID]struct{}) string {
	reason := ""
	for {
		n, err := unix.Read(fd, buf)
		if err != nil || n == 0 {
			if err != nil && !errors.Is(err, syscall.EAGAIN) {
				return firstReason(reason, "inotify_read")
			}
			return reason
		}
		reason = firstReason(reason, parseInotify(buf[:n], wdPath, marked))
	}
}

func parseInotify(data []byte, wdPath map[int32]string, marked map[dirID]struct{}) string {
	reason := ""
	off := 0
	for off+unix.SizeofInotifyEvent <= len(data) {
		ev := (*unix.InotifyEvent)(unsafe.Pointer(&data[off]))
		nameLen := int(ev.Len)
		if nameLen < 0 || off+unix.SizeofInotifyEvent+nameLen > len(data) {
			return firstReason(reason, "inotify_parse")
		}
		name := ""
		if nameLen > 0 {
			name = cString(data[off+unix.SizeofInotifyEvent : off+unix.SizeofInotifyEvent+nameLen])
		}
		mask := ev.Mask
		wd := ev.Wd
		off += unix.SizeofInotifyEvent + nameLen
		if why := classifyDirEvent(mask, wd, name, wdPath, marked); why != "" {
			reason = firstReason(reason, why)
		}
	}
	if off != len(data) {
		return firstReason(reason, "inotify_parse")
	}
	return reason
}

func cString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

func firstReason(cur, next string) string {
	if cur != "" {
		return cur
	}
	return next
}

// classifyDirEvent reports a directory that was not inode-marked up front.
// A create is always new. A move-in of a directory we already marked (rename
// inside the tree) keeps its inode mark, so that one stays complete.
func classifyDirEvent(mask uint32, wd int32, name string, wdPath map[int32]string, marked map[dirID]struct{}) string {
	if mask&unix.IN_Q_OVERFLOW != 0 {
		return "inotify_overflow"
	}
	if mask&unix.IN_ISDIR == 0 {
		return ""
	}
	if mask&unix.IN_CREATE != 0 {
		return "new_directory"
	}
	if mask&unix.IN_MOVED_TO == 0 {
		return ""
	}
	parent, ok := wdPath[wd]
	if !ok || name == "" || name == "." || name == ".." {
		return "new_directory"
	}
	id, err := dirIDOf(filepath.Join(parent, name))
	if err != nil {
		return "new_directory"
	}
	if _, known := marked[id]; !known {
		return "new_directory"
	}
	return ""
}

// unmarkedDirectory is the backstop when a new directory is still present
// and its create event was not what made the run incomplete.
func unmarkedDirectory(root string, marked map[dirID]struct{}) string {
	found := ""
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			found = "new_directory"
			return err
		}
		if !info.IsDir() {
			return nil
		}
		id, idErr := dirIDOf(path)
		if idErr != nil {
			found = "new_directory"
			return idErr
		}
		if _, ok := marked[id]; !ok {
			found = "new_directory"
			return filepath.SkipAll
		}
		return nil
	})
	if found != "" {
		return found
	}
	if err != nil {
		return "new_directory"
	}
	return ""
}

func drainFanotify(fd int, buf []byte, events map[string]fanEvent, childRoot int, absRepo string) (reason string) {
	overflow := false
	for {
		n, err := unix.Read(fd, buf)
		if err != nil || n == 0 {
			break
		}
		ov, why := parseFanotifyBuf(buf[:n], events, childRoot, absRepo)
		if why != "" {
			return why
		}
		if ov {
			overflow = true
		}
	}
	if overflow {
		return "overflow"
	}
	return ""
}

func parseFanotifyBuf(data []byte, events map[string]fanEvent, childRoot int, absRepo string) (overflow bool, reason string) {
	const metaSize = int(unsafe.Sizeof(unix.FanotifyEventMetadata{}))
	for len(data) >= metaSize {
		meta := (*unix.FanotifyEventMetadata)(unsafe.Pointer(&data[0]))
		if meta.Event_len < uint32(metaSize) {
			return true, "short_event"
		}
		if meta.Mask&unix.FAN_Q_OVERFLOW != 0 {
			overflow = true
		}
		if meta.Fd >= 0 {
			inTree, unknown := pidInChildTree(int(meta.Pid), childRoot)
			if unknown || !inTree {
				_ = unix.Close(int(meta.Fd))
				if unknown && reason == "" {
					reason = "unattributed_pid"
				}
				data = data[meta.Event_len:]
				continue
			}
			link := fmt.Sprintf("/proc/self/fd/%d", meta.Fd)
			path, err := os.Readlink(link)
			_ = unix.Close(int(meta.Fd))
			if err != nil {
				if reason == "" {
					reason = "readlink"
				}
				data = data[meta.Event_len:]
				continue
			}
			if !pathWithinRepo(path, absRepo) {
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
	return overflow, reason
}

// pathWithinRepo matches repo and its children, not a sibling such as /repo-other.
func pathWithinRepo(path, repo string) bool {
	path = filepath.Clean(path)
	repo = filepath.Clean(repo)
	if path == repo {
		return true
	}
	sep := string(os.PathSeparator)
	return strings.HasPrefix(path, repo+sep)
}

// pidInChildTree reports whether pid is root or a descendant.
// unknown is true when ancestry cannot be read; that must not be treated as "not our child".
func pidInChildTree(pid, root int) (inTree bool, unknown bool) {
	if pid <= 0 || root <= 0 {
		return false, true
	}
	seen := map[int]bool{}
	for i := 0; i < 64; i++ {
		if pid == root {
			return true, false
		}
		if pid <= 1 {
			return false, false
		}
		if seen[pid] {
			return false, true
		}
		seen[pid] = true
		ppid, ok := parentPID(pid)
		if !ok {
			return false, true
		}
		if ppid == pid {
			return false, true
		}
		pid = ppid
	}
	return false, true
}

func parentPID(pid int) (int, bool) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, false
	}
	return parseStatPPID(string(b))
}

// parseStatPPID reads ppid from /proc/pid/stat. comm is inside parentheses and
// may contain spaces and parentheses; the field split is the last ')'.
func parseStatPPID(stat string) (int, bool) {
	end := strings.LastIndex(stat, ")")
	if end < 0 || end+1 >= len(stat) {
		return 0, false
	}
	rest := strings.TrimSpace(stat[end+1:])
	fields := strings.Fields(rest)
	if len(fields) < 2 {
		return 0, false
	}
	ppid, err := strconvAtoi(fields[1])
	if err != nil {
		return 0, false
	}
	return ppid, true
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
