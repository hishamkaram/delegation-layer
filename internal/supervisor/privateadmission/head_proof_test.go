package privateadmission

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/groupfixture"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Private admission that finds an external inspection head hands the routing
// journal over to the private supervisor. An external head reached through a
// visible edge is proven before the handoff starts that supervisor: a failed
// barrier is uncertain durability from the one proof and nothing changes.
func TestPrivateAdmissionProvesAnExternalMigratedHeadBeforeHandoff(t *testing.T) {
	f := controlfixture.NewSavedControlFixture(t)
	external := f.Target
	external.ConfigPath = filepath.Join(t.TempDir(), "pueue.yml")
	external.Endpoint = "unix:" + filepath.Join(filepath.Dir(external.ConfigPath), "socket")
	successor := external
	successor.ConfigDigest = taskdigest.ComputeSHA256([]byte("external successor configuration"))
	successor.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("external successor resolved configuration"))
	generationfixture.WriteGenerationGroup(t, f.Store, supervisorgeneration.InspectionGroup(f.Store.RootID, external))
	f.Legacy, f.Target = external, successor
	client, err := pueue.NewClient(controlfixture.ParentMigrationPair(t, f, "admission"), f.Options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	err = pueue.WithBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
		groupfixture.PublishVisibleGroupEdge(ctx, t, f)
		if rejectErr := RejectPrivateAdmissionMigrationWithEndpointProof(ctx, f.Store, client, true, false); !errors.Is(rejectErr, supervisorgeneration.ErrExternalInspectionHandoffRequired) {
			t.Fatalf("fixture head does not require an external handoff: %v", rejectErr)
		}
		before := controlfixture.ParentMigrationTree(t, f.Store.Root)
		proofs, admitErr := groupfixture.WithGroupEdgeProofBarriers(t, f.Store, true, func() error {
			return resolvePrivateAdmissionMigrationWithBootstrapLock(ctx, f.Store, client, true, false)
		})
		if !errors.Is(admitErr, prooferr.ErrUncertainDurability) || proofs != 1 {
			t.Fatalf("admission over an unproven external head = %v with %d edge proofs, want uncertain durability from the one proof", admitErr, proofs)
		}
		if !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
			t.Fatal("admission changed the root before its head was proven")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The admission probe only reports whether the generation admits this
// supervisor, so it issues no proof. The exclusive transition that follows it
// starts or repairs a supervisor on the same decision, so it proves the
// private head first: a failed barrier is uncertain durability from the one
// proof and nothing changes, and a retry reaches the decision the probe
// reported.
func TestPrivateAdmissionTransitionProvesThePrivateHeadItsProbeOnlyReports(t *testing.T) {
	f, client := groupfixture.UnpreparedMigrationFixture(t)
	err := pueue.WithBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
		groupfixture.PublishVisibleGroupEdge(ctx, t, f)
		before := controlfixture.ParentMigrationTree(t, f.Store.Root)
		proofs, reported := groupfixture.WithGroupEdgeProofBarriers(t, f.Store, true, func() error {
			return RejectPrivateAdmissionMigrationWithEndpointProof(ctx, f.Store, client, true, false)
		})
		// The fixture's head is the client's own binding, which is admitted.
		if proofs != 0 || reported != nil {
			t.Fatalf("admission probe = %v with %d head proofs, want the head admitted by a report that proves nothing", reported, proofs)
		}
		transition := func() error {
			return resolvePrivateAdmissionMigrationWithBootstrapLock(ctx, f.Store, client, true, false)
		}
		proofs, admitErr := groupfixture.WithGroupEdgeProofBarriers(t, f.Store, true, transition)
		if !errors.Is(admitErr, prooferr.ErrUncertainDurability) || proofs != 1 {
			t.Fatalf("admission over an unproven private head = %v with %d head proofs, want uncertain durability from the one proof", admitErr, proofs)
		}
		if !maps.Equal(before, controlfixture.ParentMigrationTree(t, f.Store.Root)) {
			t.Fatal("admission changed the root before its head was proven")
		}
		proofs, admitErr = groupfixture.WithGroupEdgeProofBarriers(t, f.Store, false, transition)
		if proofs != 1 {
			t.Fatalf("retry issued %d head proofs, want the repeated proof", proofs)
		}
		return admitErr
	})
	if err != nil {
		t.Fatalf("retry after the barrier recovered: %v", err)
	}
}
