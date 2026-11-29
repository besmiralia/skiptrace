//go:build !linux

package main

func observeAndRunPlatform(argv []string, repo string) (childStdout, childStderr []byte, eventLines []string, exitCode int) {
	return nil, nil, []string{stEvent("incomplete not_linux")}, 1
}
