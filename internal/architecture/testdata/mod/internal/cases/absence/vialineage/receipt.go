// Package vialineage consumes a record from a newly extracted package.
package vialineage

import (
	"errors"
	"io/fs"
	"os"

	"example.test/fixture/internal/task/lineage"
)

// Missing can receive a record error from the nested store.
func Missing(err error) bool {
	if errors.Is(err, lineage.ErrReceipt) {
		return false
	}
	return errors.Is(err, fs.ErrNotExist) // want "classify/decide errors.Is decides fs.ErrNotExist outside task.RecordAbsent on an error not from a plain filesystem call"
}

// FileMissing decides absence of a plain file in the same consumer.
func FileMissing(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}
