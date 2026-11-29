//go:build !linux

package main

func observeAndRunPlatform(argv []string, repo string) ([]string, int) {
	return nil, 1
}