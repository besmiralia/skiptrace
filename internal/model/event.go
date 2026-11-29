package model

// Event is a single observation from an observer backend.
type Event struct {
	Kind string // open, exec, access, dir, close_write, modify, overflow, error, io_uring
	Path string
	PID  int
}
