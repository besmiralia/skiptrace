//go:build !skiptrace_fake

package observe

func newFakeObserver() Observer { return nil }
