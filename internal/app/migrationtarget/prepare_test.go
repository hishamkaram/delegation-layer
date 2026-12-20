package migrationtarget

import (
	"errors"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// The recorded-target wrapper adds the pending-transition refusal only to a
// failure that means one. A failed durability proof reached after the
// selection's own proof succeeded keeps its class.
func TestRecordedTransitionPendingKeepsUncertainDurability(t *testing.T) {
	uncertain := errors.Join(prooferr.ErrUncertainDurability, errors.New("injected second journal barrier failure"))
	var refusal *recoveryfault.PrivateRecoveryError
	if err := recordedTransitionPending(uncertain); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) || errors.As(err, &refusal) {
		t.Fatalf("failed proof = %v; want it unchanged", err)
	}
	if err := recordedTransitionPending(queueprotocol.ErrBinding); !errors.As(err, &refusal) || refusal.ReasonCode != "transition_pending" || !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("binding refusal = %v; want a pending transition", err)
	}
}
