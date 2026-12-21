package existingtask

import (
	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/admissioncleanup"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionfailure"
)

func (result ExistingTaskResult) Err() error {
	err := result.Failure
	if result.Creation != nil {
		err = result.Creation.Err()
	}
	if result.Submission != nil {
		err = result.Submission.Err()
		if result.Retried {
			err = submissionfailure.SubmissionFailure(err, result.Submission.Admission == task.AdmissionAdmitted)
		}
	}
	err = admissioncleanup.JoinClose(err, result.TaskCloseError)
	if err != nil {
		err = admissionfailure.WithStage("existing-task", err)
	}
	return err
}
