package indexrecord

import (
	"errors"
	"fmt"
)

// IndexKind selects an existing record family. It grants no control authority.
type IndexKind string

const (
	IndexLocal  IndexKind = "local"
	IndexRemote IndexKind = "remote"
)

func (kind IndexKind) Directory() (string, error) {
	switch kind {
	case IndexLocal:
		return "tasks", nil
	case IndexRemote:
		return "remote-refs", nil
	default:
		return "", fmt.Errorf("invalid index record family %q", kind)
	}
}

// IndexCandidate counts one directory entry, including unsafe entries and
// directories with invalid names, but no stray file. Err is a source fault,
// never a fabricated task outcome.
type IndexCandidate struct {
	ID  string
	Err error
}

func ValidateLimit(limit int) error {
	if limit < 1 || limit > 1024 {
		return errors.New("index batch limit must be 1..1024")
	}
	return nil
}
