package launchcheck_test

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runtimefixture"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestOuterDeadlineCannotExtendBudgetOrSkipFinalization(t *testing.T) {
	td, permit, plan, _ := runfixture.WithPlan(t, "echo", runtimefixture.Pending)
	request, _, err := td.PreparedRecords()
	runfixture.Require(t, err)
	clock := clockfixture.NewAdvancing()
	startCalls, preflightCalls := 0, 0
	result := execution.Run(td, permit, plan, execution.Options{
		Clock: clock, Deadline: clock.Now().Add(time.Duration(request.BudgetNanos) + time.Second),
		PreflightPlan: func(execution.PreflightScope, execution.Plan) (execution.Plan, error) {
			preflightCalls++
			return execution.Plan{}, errors.New("unexpected preflight")
		},
		Hooks: execution.Hooks{Start: func(*exec.Cmd) error {
			startCalls++
			return errors.New("unexpected provider launch")
		}},
	})
	assertPendingRuntimeRejected(t, td, result)
	if preflightCalls != 0 || startCalls != 0 {
		t.Fatalf("invalid deadline reached preflight=%d or Start=%d", preflightCalls, startCalls)
	}
	if !strings.Contains(string(runfixture.Payload(t, td, result.Outcome)), taskfault.ErrIdentityMismatch.Error()) {
		t.Fatalf("invalid deadline did not seal its identity refusal: %+v", result.Outcome)
	}
}
