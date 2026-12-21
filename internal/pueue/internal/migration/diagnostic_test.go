package migration

import (
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// A migration step that stopped on a failed durability proof keeps that class:
// it is never reported as requiring migration, and a retry repeats the proof.
// Every other step failure still requires migration.
func TestPrivateMigrationStepKeepsAFailedProofUncertain(t *testing.T) {
	proof := fmt.Errorf("%w: post-rename barrier: injected", prooferr.ErrUncertainDurability)
	if err := StepFailure("publish successor", proof); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("step over a failed proof = %v, want uncertain durability alone", err)
	}
	cause := errors.Join(protocol.ErrBinding, errors.New("journal changed"))
	if err := StepFailure("publish successor", cause); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || !errors.Is(err, protocol.ErrBinding) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("step over an ordinary failure = %v, want a migration requirement keeping its cause", err)
	}
}
