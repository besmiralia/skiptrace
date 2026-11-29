//go:build linux

package engine

import "golang.org/x/sys/unix"

func unamePlatform(u *unixUname) error {
	var raw unix.Utsname
	if err := unix.Uname(&raw); err != nil {
		return err
	}
	copy(u.Sysname[:], unix.ByteSliceToString(raw.Sysname[:]))
	copy(u.Release[:], unix.ByteSliceToString(raw.Release[:]))
	return nil
}
