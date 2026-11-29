package store

import "fmt"

// ErrCorruptRecords means one or more record files could not be read; planning must not skip.
type ErrCorruptRecords struct {
	Count int
}

func (e ErrCorruptRecords) Error() string {
	return fmt.Sprintf("%d unreadable record file(s)", e.Count)
}
