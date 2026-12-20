package group

import (
	"context"
	"errors"
	"testing"
	"time"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/groupfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// An upgrade's inspection completion that finds the head already current
// reports the inspection complete. The head was reached through a completed
// edge, so the edge is proven first: a failed barrier is uncertain
// durability and nothing is reported complete; a retry repeats the proof.
// Once the head's own journal exists the same completion proves nothing.
func TestUpgradeInspectionCompletionProvesTheHeadItFindsCurrent(t *testing.T) {
	f, client := groupfixture.UnpreparedMigrationFixture(t)
	groupfixture.PublishVisibleGroupEdge(t.Context(), t, f)
	guard := upgradeInspectionGuard(allowedUpgradeInspectionCommit)
	complete := func() error { return runUpgradeInspection(t, f, client, guard) }

	proofs, err := groupfixture.WithGroupEdgeProofBarriers(t, f.Store, true, complete)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || proofs != 1 {
		t.Fatalf("completion over an unproven head = %v with %d edge proofs, want uncertain durability from the one proof", err, proofs)
	}
	proofs, err = groupfixture.WithGroupEdgeProofBarriers(t, f.Store, false, complete)
	if err != nil || proofs != 1 {
		t.Fatalf("completion retry = %v with %d edge proofs, want the repeated proof", err, proofs)
	}

	group, err := inspectiongroup.OpenGroupWithMigration(t.Context(), f.Store, f.Target, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = group.Close(); err != nil {
		t.Fatal(err)
	}
	proofs, err = groupfixture.WithGroupEdgeProofBarriers(t, f.Store, false, complete)
	if err != nil || proofs != 0 {
		t.Fatalf("completion on an established head = %v with %d edge proofs, want none", err, proofs)
	}
	proofs, err = groupfixture.WithGroupEdgeProofBarriers(t, f.Store, false, func() error {
		_, dueErr := UpgradeInspectionCleanupDue(t.Context(), f.Store, "")
		return dueErr
	})
	if err != nil || proofs != 0 {
		t.Fatalf("cleanup-due report = %v with %d edge proofs, want none", err, proofs)
	}
}

// A migration that finds its edge already complete skips the work the edge
// stands for, so the visible edge is proven before the skip.
func TestCompletedInspectionEdgeIsProvenBeforeItsMigrationIsSkipped(t *testing.T) {
	skips := map[string]func(context.Context, controlfixture.ParentMigrationFixture, *pueue.Client, supervisorgeneration.Generation, grouprecord.GroupRequestRecord) error{
		"migration callback": func(ctx context.Context, f controlfixture.ParentMigrationFixture, client *pueue.Client, _ supervisorgeneration.Generation, legacy grouprecord.GroupRequestRecord) error {
			return MigrateInspectionGroup(ctx, f.Store, client, time.Second, legacy)
		},
		"pending recovery": func(ctx context.Context, f controlfixture.ParentMigrationFixture, _ *pueue.Client, due supervisorgeneration.Generation, _ grouprecord.GroupRequestRecord) error {
			return supervisorgeneration.CompletePendingGroupMigrationWithLock(ctx, f.Store, due)
		},
	}
	for name, skip := range skips {
		t.Run(name, func(t *testing.T) {
			f, client := groupfixture.UnpreparedMigrationFixture(t)
			err := pueue.WithBootstrapLockContext(t.Context(), f.Store.Root, func(ctx context.Context) error {
				due := recoveryGeneration(t, ctx, f)
				legacy, _ := groupfixture.PublishVisibleGroupEdge(ctx, t, f)
				run := func() error { return skip(ctx, f, client, due, legacy) }
				proofs, skipErr := groupfixture.WithGroupEdgeProofBarriers(t, f.Store, true, run)
				// A failed proof is retried; it is no reason to migrate.
				if !errors.Is(skipErr, prooferr.ErrUncertainDurability) || errors.Is(skipErr, grouprecord.ErrGroupMigrationRequired) || proofs != 1 {
					t.Fatalf("skip over an unproven edge = %v with %d edge proofs, want uncertain durability from the one proof and no migration requirement", skipErr, proofs)
				}
				proofs, skipErr = groupfixture.WithGroupEdgeProofBarriers(t, f.Store, false, run)
				if proofs != 1 {
					t.Fatalf("skip retry issued %d edge proofs, want the repeated proof", proofs)
				}
				return skipErr
			})
			if err != nil {
				t.Fatalf("skip retry after the barrier recovered: %v", err)
			}
		})
	}
}

// Each supervisor transition below acts on the inspection head: it publishes
// a predecessor, retires a recovery alias, migrates or starts a private
// supervisor. With the head reached through
// a visible migration edge whose own journal does not exist yet, each proves
// the edge first: a failed barrier is uncertain durability from exactly one
// proof and leaves the root unchanged, and a retry repeats every proof the
// transition owes. Group preparation owes two: its own before it publishes
// the head's supervisor as predecessor, and the alias retirement's.
func TestSupervisorTransitionsProveTheMigratedHeadBeforeActing(t *testing.T) {
	sites := map[string]func(context.Context, controlfixture.ParentMigrationFixture, *pueue.Client) error{
		"inspection group preparation": func(ctx context.Context, f controlfixture.ParentMigrationFixture, client *pueue.Client) error {
			return prepareInspectionGroupSupervisor(ctx, f.Store, client, true)
		},
		"migration entry reconciliation": func(ctx context.Context, f controlfixture.ParentMigrationFixture, client *pueue.Client) error {
			_, err := reconcileInspectionMigrationEntryWithLock(ctx, f.Store, client)
			return err
		},
		"completed recovery retirement": func(ctx context.Context, f controlfixture.ParentMigrationFixture, client *pueue.Client) error {
			return supervisorgeneration.ClearCompletedInspectionRecovery(ctx, f.Store, client)
		},
		"group generation recovery": func(ctx context.Context, f controlfixture.ParentMigrationFixture, client *pueue.Client) error {
			return supervisorgeneration.RecoverInspectionGroupGenerationWithLock(ctx, f.Store, client, false)
		},
	}
	for name, act := range sites {
		t.Run(name, func(t *testing.T) {
			retryProofs := 1
			if name == "inspection group preparation" {
				retryProofs = 2
			}
			groupfixture.RequireHeadProofBeforeTransition(t, retryProofs, act)
		})
	}
}
