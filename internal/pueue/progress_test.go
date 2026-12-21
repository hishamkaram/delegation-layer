package pueue

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
)

func TestDispatchedPredecessorProgressRequiresExactDurableSubject(t *testing.T) {
	f, pending := upgradeUnclosedMigrationFixture(t, true)
	binding := f.client.Binding()
	for _, test := range []struct {
		name     string
		cause    error
		progress bool
	}{
		{"exact endpoint unavailable", protocol.ErrUnknown, true},
		{"unrelated missing file", os.ErrNotExist, false},
		{"cancelled observation", errors.Join(protocol.ErrUnknown, context.Canceled), false},
		{"joined storage fault", errors.Join(protocol.ErrUnknown, os.ErrPermission), false},
		{"joined identity fault", errors.Join(protocol.ErrUnknown, protocol.ErrBinding), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := dispatchedPredecessorObservationError(f.base, binding, pending, test.cause)
			var result *upgradestate.PrivateUpgradeError
			progress := errors.As(err, &result) && result.ReasonCode == "handoff_in_progress" && errors.Is(err, upgradestate.ErrPrivateUpgradePending)
			if progress != test.progress || !errors.Is(err, test.cause) {
				t.Fatalf("progress=%t err=%v", progress, err)
			}
		})
	}
	changed := pending
	changed.LegacyProcessStart = "different-incarnation"
	if err := dispatchedPredecessorObservationError(f.base, binding, changed, protocol.ErrUnknown); errors.Is(err, upgradestate.ErrPrivateUpgradePending) {
		t.Fatalf("changed journal subject became progress: %v", err)
	}
	requested := pending
	requested.LegacyShutdownDispatched = false
	if err := dispatchedPredecessorObservationError(f.base, binding, requested, protocol.ErrUnknown); errors.Is(err, upgradestate.ErrPrivateUpgradePending) {
		t.Fatalf("requested-only shutdown became progress: %v", err)
	}
	other := binding
	other.Endpoint = "unix:/unrelated-endpoint"
	if err := dispatchedPredecessorObservationError(f.base, other, pending, protocol.ErrUnknown); errors.Is(err, upgradestate.ErrPrivateUpgradePending) {
		t.Fatalf("unrelated endpoint became progress: %v", err)
	}
}
