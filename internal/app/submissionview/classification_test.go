package submissionview

import (
	"errors"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestExistingSubmissionFailureKeepsUncertainSubmissionCode(t *testing.T) {
	_, _, result := MarkFailure(controlresponse.New("dispatch"), 0, errors.Join(queueprotocol.ErrUnknown, pueue.ErrSubmissionUncertain, errors.New("submission outcome unavailable")))
	failure := dispatchfailure.Classify(result, "created")
	if failure.Code != "task_submission_uncertain" ||
		failure.Stage != "submit-task" || failure.NextAction != "check_status" {
		t.Fatalf("submission failure was not classified consistently: %+v", failure)
	}
}

func TestEnqueueFailureKeepsDurableTaskAndDirectsStatusRecovery(t *testing.T) {
	response := controlresponse.New("dispatch")
	response.Admission = task.AdmissionAdmitted.String()
	_, _, result := MarkFailure(response, 0, errors.Join(pueue.ErrEnqueueUncertain, errors.New("enqueue outcome unavailable")))
	failure := dispatchfailure.Classify(result, "created")
	if failure.Code != "task_launch_uncertain" ||
		failure.Stage != "enqueue-task" || failure.NextAction != "check_status" {
		t.Fatalf("staged launch failure was not classified for exact recovery: %+v", failure)
	}
}

func TestDispatchSubmissionFailureDistinguishesPreparationAndEvidence(t *testing.T) {
	_, _, preparation := MarkFailure(controlresponse.New("dispatch"), 0, errors.New("runner validation failed"))
	preparationFailure := dispatchfailure.Classify(preparation, "created")
	if preparationFailure.Code != "task_submission_preparation_failed" ||
		preparationFailure.Stage != "prepare-task-submission" || preparationFailure.NextAction != "check_status" {
		t.Fatalf("pre-submit failure was reported as uncertain or unrecoverable: %+v", preparationFailure)
	}

	evidenceResponse := controlresponse.New("dispatch")
	evidenceResponse.Admission = task.AdmissionAdmitted.String()
	_, _, evidence := MarkFailure(evidenceResponse, 0, errors.New("receipt persistence failed"))
	evidenceFailure := dispatchfailure.Classify(evidence, "created")
	if evidenceFailure.Code != "task_operation_failed" ||
		evidenceFailure.Stage != "record-submission-evidence" || evidenceFailure.NextAction != "check_status" {
		t.Fatalf("post-submit evidence failure was misclassified: %+v", evidenceFailure)
	}
}
