package submissionfailure

import (
	"errors"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func SubmissionFailure(err error, admitted bool) error {
	if err != nil {
		stage := "prepare-task-submission"
		switch {
		case errors.Is(err, pueue.ErrSubmissionUncertain):
			stage = "submit-task"
		case errors.Is(err, pueue.ErrEnqueueUncertain):
			stage = "enqueue-task"
		case admitted:
			stage = "record-submission-evidence"
		}
		err = admissionfailure.WithStage(stage, err)
	}
	return err
}
