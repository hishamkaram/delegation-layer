package submissionview

import (
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/taskview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionresult"

	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"
)

func Result(response controlresponse.Envelope, submitted submissionresult.SubmissionResult) (controlresponse.Envelope, int, error) {
	taskview.Apply(&response, submitted.Observation, "")
	result, exitCode, cause := response, 0, error(nil)
	if submitted.Failure != nil {
		fallback := 1
		if submitted.Stage == submissionresult.SubmissionProfile || submitted.Stage == submissionresult.SubmissionRunner || submitted.Stage == submissionresult.SubmissionRunnerValidation {
			fallback = 2
		}
		code := fallback
		if submitted.Stage != submissionresult.SubmissionRecords {
			code = exitcode.Classify(submitted.Failure, fallback)
		}
		result, exitCode, cause = commandfailure.Result(response, submitted.Failure, code)
	}
	result, exitCode, cause = commandfailure.AfterClose(result, exitCode, cause, submitted.PermitReleaseError)
	return commandfailure.AfterClose(result, exitCode, cause, submitted.TaskCloseError)
}
