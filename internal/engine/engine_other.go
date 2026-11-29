//go:build !linux

package engine

import "fmt"

func unamePlatform(u *unixUname) error {
	return fmt.Errorf("uname not available")
}
