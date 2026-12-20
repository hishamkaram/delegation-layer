package ownedpath

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/remotedata/privatedir"
)

func Open(parent, path string, create bool) (*os.Root, error) {
	rel, err := filepath.Rel(parent, path)
	if err != nil {
		return nil, err
	}
	current, err := os.OpenRoot(parent)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		next, e := privatedir.Open(current, part, create)
		e = errors.Join(e, current.Close())
		if e != nil {
			if next != nil {
				e = errors.Join(e, next.Close())
			}
			return nil, e
		}
		current = next
	}
	return current, nil
}
