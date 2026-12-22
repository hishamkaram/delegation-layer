package schedulerhost

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

func TestRetentionFailureDoesNotProjectUnverifiedPolicy(t *testing.T) {
	stale := hostretention.Status{State: hostretention.Idle, Source: hostretention.Saved, OlderThan: "30d"}
	for _, tc := range []struct {
		err            error
		reason, action string
	}{
		{protocol.ErrIdentity, "retention_report_invalid", "stop_and_report"},
		{protocol.ErrIncompatible, "retention_report_invalid", "stop_and_report"},
		{errors.Join(hostretention.ErrInvalid, context.Canceled), "retention_report_invalid", "stop_and_report"},
		{context.DeadlineExceeded, "retention_unobserved", "retry_scheduler_status"},
	} {
		got := projectRetention(stale, tc.err)
		want := hostretention.Status{State: hostretention.Unknown, Reason: tc.reason, NextAction: tc.action}
		if got == nil || *got != want {
			t.Fatalf("observation failure %v produced %+v, want %+v", tc.err, got, want)
		}
	}
}
