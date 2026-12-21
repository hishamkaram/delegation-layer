package scheduledefinition

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestScheduleCreateCleanupRetainsAttemptGuidanceAndFaults(t *testing.T) {
	writeFault, closeFault := errors.New("create fault"), errors.New("close fault")
	for _, tc := range []struct {
		name     string
		state    contract.State
		action   string
		cause    error
		closeErr error
		want     string
	}{
		{name: "pre-write refusal", cause: task.ErrLockBusy},
		{name: "pre-write cleanup fault", cause: task.ErrLockBusy, closeErr: closeFault},
		{name: "committed cleanup fault", state: contract.StateEnabled, closeErr: closeFault, want: "inspect_schedule"},
		{name: "uncertain attempt cleanup fault", action: "inspect_schedule", cause: writeFault, closeErr: closeFault, want: "inspect_schedule"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := controlresponse.New("schedule")
			response.Schedule = &scheduleview.Response{ID: schedulefixture.ID, State: tc.state, NextAction: tc.action}
			result, code, cause := response, 0, error(nil)
			if tc.cause != nil {
				result, code, cause = commandfailure.Result(response, tc.cause, 1)
			}
			result, code, cause = afterClose(result, code, cause, tc.closeErr)
			if code != 1 || result.Schedule.NextAction != tc.want {
				t.Fatalf("cleanup code=%d action=%q; want 1 and %q", code, result.Schedule.NextAction, tc.want)
			}
			if tc.cause != nil && !errors.Is(cause, tc.cause) {
				t.Fatalf("original fault lost: %v", cause)
			}
			if tc.closeErr != nil && !errors.Is(cause, tc.closeErr) {
				t.Fatalf("cleanup fault lost: %v", cause)
			}
		})
	}
}
