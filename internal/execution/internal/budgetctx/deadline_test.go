package budgetctx

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestUnlimitedExecutionRejectsForeignWallDeadline(t *testing.T) {
	now := time.Now()
	deadline, err := Deadline(policy.UnlimitedExecutionBudget(), now, now.Add(time.Minute))
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || !deadline.IsZero() {
		t.Fatalf("foreign bound changed unlimited execution: %v %v", deadline, err)
	}
	deadline, err = Deadline(policy.UnlimitedExecutionBudget(), now, time.Time{})
	if err != nil || !deadline.IsZero() {
		t.Fatalf("unlimited acquired a bound: %v %v", deadline, err)
	}
}
