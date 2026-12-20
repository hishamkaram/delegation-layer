package submissionview

import (
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	tasksubmissionfailure "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionfailure"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func MarkFailure(result controlresponse.Envelope, code int, cause error) (controlresponse.Envelope, int, error) {
	if cause != nil {
		cause = tasksubmissionfailure.SubmissionFailure(cause, result.Admission == task.AdmissionAdmitted.String())
		result.SetError(cause)
	}
	return result, code, cause
}
