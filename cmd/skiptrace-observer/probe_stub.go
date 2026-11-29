//go:build !linux

package main

import "fmt"

func probeFanotify(repo string) error {
	return fmt.Errorf("fanotify requires linux")
}
