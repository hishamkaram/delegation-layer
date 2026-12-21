package control_test

import (
	"errors"
	"maps"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/groupfixture"
	supervisorroutefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/routefixture"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// A continuation is admitted on the client this probe returns, so the head
// that selects the active generation is proven first: a failed barrier is
// uncertain durability, returns no client and changes nothing.
func TestContinuationProbeProvesTheHeadThatSelectsItsClient(t *testing.T) {
	fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	generationfixture.WriteGenerationGroup(t, fixture.Store, supervisorgeneration.InspectionGroup(fixture.Store.RootID, fixture.Target))
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	var client *pueue.Client
	prepare := func() (err error) {
		client, err = (supervisorcontrol.ControlRuntime{Options: fixture.Options}).PrepareContinuation(t.Context(), fixture.Store, source)
		return err
	}
	proofs, err := groupfixture.WithGroupEdgeProofBarriers(t, fixture.Store, true, prepare)
	if client != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || proofs != 1 {
		t.Fatalf("continuation over an unproven head = client %v, %v with %d head proofs; want uncertain durability from the one proof and no client", client, err, proofs)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("continuation changed the root before its head was proven")
	}
	proofs, err = groupfixture.WithGroupEdgeProofBarriers(t, fixture.Store, false, prepare)
	if client != nil {
		defer func() {
			if closeErr := client.CloseAfterPending(err); closeErr != nil {
				t.Error(closeErr)
			}
		}()
	}
	if err != nil || client == nil || proofs != 1 {
		t.Fatalf("continuation retry = client %v, %v with %d head proofs; want a client behind the repeated proof", client, err, proofs)
	}
}
