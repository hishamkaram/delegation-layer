package stopassert

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func AcceptedPending(t *testing.T, result protocol.StopResult, err error) {
	t.Helper()
	pendingOnly := prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, protocol.ErrPending) || errors.Is(cause, context.DeadlineExceeded)
	})
	if !result.Accepted || result.Stopped || !pendingOnly {
		t.Fatalf("accepted stop lost uncertainty or invented a concrete fault: %+v %v; leaves %s", result, err, errorLeaves(err))
	}
}

// errorLeaves names each leaf type of err, so a misclassified join is visible.
func errorLeaves(err error) string {
	var leaves []string
	prooferr.AllErrorCauses(err, func(cause error) bool {
		leaves = append(leaves, fmt.Sprintf("%T(%v)", cause, cause))
		return true
	})
	return strings.Join(leaves, ", ")
}
