// Package privatedir models directory opening and creation for the proof guard.
package privatedir

import (
	"os"
)

// Open opens, or with create makes, a directory.
func Open(parent *os.Root, name string, create bool) (*os.Root, error) {
	if create {
		if err := parent.Mkdir(name, 0o700); err != nil {
			return nil, err
		}
	}
	return parent.OpenRoot(name)
}
