package creationview

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestCreationProjectionPreservesPrimaryFailureAndClosureOrder(t *testing.T) {
	closeFault := errors.New("task close failed")
	submitted := submissionresult.SubmissionResult{
		Observation:        projected.Observation{Admission: task.AdmissionAdmitted, AdmissionObserved: true},
		PermitReleaseError: providercontract.ErrAuthenticationBlocked, TaskCloseError: closeFault,
	}
	response := controlresponse.New("dispatch")
	response.Status, response.TaskRecord = "created", "created"
	response.Failure = &failureview.Failure{Code: "old_recovery"}
	created := taskcreation.CreationResult{Submission: &submitted}
	result, exitCode, resultErr := Result(response, "fixture", created)
	if exitCode != 1 || result.Status != "created" || result.TaskRecord != "created" || result.Failure != nil {
		t.Fatalf("creation reclassified late closure or unobserved task presence: %+v", result)
	}
	if !errors.Is(resultErr, providercontract.ErrAuthenticationBlocked) || !errors.Is(resultErr, closeFault) {
		t.Fatalf("creation lost closure causes: %v", resultErr)
	}
	var stage *failure.StageError
	if !errors.As(resultErr, &stage) || stage.Stage() != "record-submission-evidence" || result.Admission != task.AdmissionAdmitted.String() {
		t.Fatalf("creation lost admitted submission stage: %+v, %v", result, resultErr)
	}
	if result.Error != submitted.Err().Error() {
		t.Fatalf("creation changed closure error bytes: got %q want %q", result.Error, submitted.Err())
	}
}
