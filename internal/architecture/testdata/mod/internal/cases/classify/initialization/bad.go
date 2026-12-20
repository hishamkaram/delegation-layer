package initialization

import (
	"errors"

	"example.test/fixture/internal/task/recordfault"

	tdtask "example.test/fixture/internal/task"
)

// startupFault holds what each init composes.
var startupFault error

// The first init composes beside a dynamic error.
func init() {
	startupFault = errors.Join(tdtask.ErrEvidenceFault, errors.New("first")) // want "classify/compose task.ErrEvidenceFault composed beside dynamic errors.New(\"first\") outside prooferr.Classify"
}

// The second init, in the same file, composes again.
func init() {
	startupFault = errors.Join(recordfault.ErrIdentityMismatch, errors.New("second")) // want "classify/compose recordfault.ErrIdentityMismatch composed beside dynamic errors.New(\"second\") outside prooferr.Classify"
}
