package initialization

import (
	"errors"

	"example.test/fixture/internal/task/recordfault"

	"example.test/fixture/internal/task/prooferr"

	tdtask "example.test/fixture/internal/task"
)

// classifiedStartup holds what each init classifies.
var classifiedStartup error

// The first init classifies its dynamic cause.
func init() {
	classifiedStartup = prooferr.Classify(tdtask.ErrEvidenceFault, errors.New("first"))
}

// The second init, in the same file, classifies again.
func init() {
	classifiedStartup = prooferr.Classify(recordfault.ErrIdentityMismatch, errors.New("second"))
}
