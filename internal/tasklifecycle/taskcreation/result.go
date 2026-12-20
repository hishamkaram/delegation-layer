package taskcreation

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionfailure"
)

func creationFailure(result CreationResult, stage CreationStage, err error) CreationResult {
	result.Stage, result.Failure = stage, err
	return result
}

func (result CreationResult) Err() error {
	if result.Submission == nil {
		return result.Failure
	}
	err := annotateMissingDispatchStage("submitting ordinary task", result.Submission.Err())
	return errors.Join(result.Failure, submissionfailure.SubmissionFailure(err, result.Submission.Admission == task.AdmissionAdmitted))
}
