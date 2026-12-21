// Package viasupervisor decides absence while importing only supervisor
// among the durability stores.
package viasupervisor

import (
	"errors"
	"io/fs"
	"os"

	"example.test/fixture/internal/supervisor/scheduling/submission"
)

// Store keeps the import in use.
var Store = submission.SubmissionGate

// recordAbsent decides absence of an error that may come from a record
// store outside task.RecordAbsent.
func recordAbsent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) // want "classify/decide errors.Is decides fs.ErrNotExist outside task.RecordAbsent on an error not from a plain filesystem call"
}

// fileAbsent decides absence of its own plain filesystem error.
func fileAbsent(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// Decide keeps both decisions referenced.
func Decide(err error, path string) (bool, bool) {
	return recordAbsent(err), fileAbsent(path)
}
