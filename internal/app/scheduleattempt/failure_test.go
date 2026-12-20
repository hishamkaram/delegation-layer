package scheduleattempt

import (
	"testing"

	taskresourcepressure "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcepressure"
)

func TestSchedulerPressureFailureDoesNotRecommendRetryingClaim(t *testing.T) {
	failure := Failure(&taskresourcepressure.ResourcePressureError{}, "not_created")
	if failure == nil || failure.Code != "resource_pressure" || failure.NextAction != "wait_next_occurrence" {
		t.Fatalf("scheduler recommends retrying claimed occurrence: %+v", failure)
	}
}
