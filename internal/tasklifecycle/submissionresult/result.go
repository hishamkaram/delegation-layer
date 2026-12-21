package submissionresult

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
)

type SubmissionStage uint8

const (
	SubmissionClient SubmissionStage = iota
	SubmissionProfile
	SubmissionRunner
	SubmissionRunnerValidation
	SubmissionSession
	SubmissionPermit
	SubmissionObservation
	SubmissionRecords
)

// SubmissionResult retains the primary failure and exact closure phases.
// A late close error cannot retroactively change the primary observation.
type SubmissionResult struct {
	projected.Observation
	Stage              SubmissionStage
	Failure            error
	PermitReleaseError error
	TaskCloseError     error
}

func Failed(stage SubmissionStage, err error) SubmissionResult {
	return SubmissionResult{Stage: stage, Failure: err}
}

// Err preserves the same primary -> permit release -> task close join order.
func (result SubmissionResult) Err() error {
	err := result.Failure
	if result.PermitReleaseError != nil {
		err = errors.Join(err, result.PermitReleaseError)
	}
	if result.TaskCloseError != nil {
		err = errors.Join(err, result.TaskCloseError)
	}
	return err
}
