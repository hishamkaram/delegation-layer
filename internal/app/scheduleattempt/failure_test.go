package scheduleattempt

import (
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskresourcepressure "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcepressure"
)

func TestSchedulerPressureFailureDoesNotRecommendRetryingClaim(t *testing.T) {
	failure := Failure(&taskresourcepressure.ResourcePressureError{}, "not_created")
	if failure == nil || failure.Code != "resource_pressure" || failure.NextAction != "wait_next_occurrence" {
		t.Fatalf("scheduler recommends retrying claimed occurrence: %+v", failure)
	}
}

func TestScheduledTaskWaitsForItsNextOccurrenceWhenTheSupervisorIsStarting(t *testing.T) {
	failure := Failure(admissionfailure.WithStage("start-supervisor", startcontention.InProgress(task.ErrLockBusy)), "not_created")
	if failure == nil || failure.Code != "supervisor_setup_failed" || failure.NextAction != "wait_next_occurrence" {
		t.Fatalf("a supervisor start in progress stopped the schedule: %+v", failure)
	}
}
