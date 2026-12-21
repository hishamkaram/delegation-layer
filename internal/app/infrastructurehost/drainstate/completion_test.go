package drainstate_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/retainedfault"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/drainstate"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
)

func TestCleanDrainIncompleteRejectsIndependentPendingAndFaults(t *testing.T) {
	pending := &upgradestate.PrivateUpgradeError{ReasonCode: "drain_incomplete", Err: upgradestate.ErrPrivateUpgradePending}
	for _, tc := range []struct {
		name  string
		cause error
		want  bool
	}{
		{"clean", pending, true},
		{"canceled", errors.Join(pending, context.Canceled), false},
		{"deadline", errors.Join(pending, context.DeadlineExceeded), false},
		{"cleanup", &retainedfault.Error{Cause: pending}, false},
		{"unknown", errors.Join(pending, queueprotocol.ErrUnknown), false},
		{"other pending reason", errors.Join(pending, &upgradestate.PrivateUpgradeError{ReasonCode: "predecessor_wait_pending", Err: upgradestate.ErrPrivateUpgradePending}), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if drainstate.Incomplete(tc.cause) != tc.want {
				t.Fatalf("drain advancement borrowed another error: %v", tc.cause)
			}
		})
	}
}
