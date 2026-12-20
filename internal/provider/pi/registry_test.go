package pi

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestPiRecoveryRegistryResolvesOneCurrentTargetPerMode(t *testing.T) {
	registry, err := predicate.New(Registration().Interpreters...)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		target := picontract.ReferenceForMode(mode)
		for _, source := range picontract.RecoverableReferencesForMode(mode) {
			recovery, resolveErr := registry.ResolveRecovery(source)
			if resolveErr != nil || !recovery.Target().Equal(target) {
				t.Fatalf("%s v%s recovery=%v err=%v", mode, source.Version, recovery, resolveErr)
			}
		}
		if _, resolveErr := registry.ResolveRecovery(target); !errors.Is(resolveErr, predicate.ErrRecoveryUnsupported) {
			t.Fatalf("%s current predicate resolved a recovery target: %v", mode, resolveErr)
		}
	}
	for _, unrecoverable := range []predicateref.PredicateRef{picontract.ReadOnlyV4Reference(), picontract.WorkspaceWriteV5Reference(), picontract.WorkspaceWriteV4Reference(), picontract.ReadOnlyV3Reference(), picontract.LegacyReference()} {
		if _, resolveErr := registry.ResolveRecovery(unrecoverable); !errors.Is(resolveErr, predicate.ErrRecoveryUnsupported) {
			t.Fatalf("v%s mode %s unexpectedly recoverable: %v", unrecoverable.Version, unrecoverable.Mode, resolveErr)
		}
	}
	if _, resolveErr := registry.ResolveRecovery(picontract.WorkspaceWriteV8Reference()); resolveErr != nil {
		t.Fatalf("workspace-write v8 recovery: %v", resolveErr)
	}
	crossMode, err := registry.ResolveRecovery(picontract.ReadOnlyV6Reference())
	if err != nil || crossMode.Target().Mode != picontract.ModeReadOnly {
		t.Fatalf("read-only v6 resolved across modes: %v %v", crossMode, err)
	}
}
