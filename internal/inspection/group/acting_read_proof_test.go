package group

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/inspection/group/internal/edgerecord"

	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/testutil/journaltest"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A probe that verified the group request owes its proof. When the proof
// fails, a group or observation that is also missing is not reported as a
// plain "not established yet": the failed proof reaches the caller.
func TestProbeGroupReportsAFailedProofInsteadOfAbsence(t *testing.T) {
	for _, name := range []string{"group missing from snapshot", "observation missing"} {
		t.Run(name, func(t *testing.T) {
			store, group := openTestGroup(t)
			snapshot := testGroupSnapshot(group.Name()+"-other", "Running", 1)
			if name == "observation missing" {
				snapshot = testGroupSnapshot(group.Name(), "Running", 1)
			}
			rootDir := filepath.Join(store.Root, "inspection-group")
			var ready bool
			probe := func() (err error) {
				ready, err = ProbeGroupContext(t.Context(), store, groupTestBinding(), snapshot)
				return err
			}
			if _, err := journaltest.WithBarriers(t, store, rootDir, probe); !errors.Is(err, prooferr.ErrUncertainDurability) || ready {
				t.Fatalf("probe over a failed proof = ready %t, %v; want uncertain durability", ready, err)
			}
			if _, err := journaltest.WithBarriers(t, store, "", probe); err != nil || ready {
				t.Fatalf("probe after the barrier recovered = ready %t, %v; want a plain not-ready", ready, err)
			}
		})
	}
}

// An unmigrated head is the root request, and no edge or successor journal
// stands witness for it: an acting read proves it with the one barrier of the
// root journal on every call and returns no head when that fails.
func TestProveGroupHeadProvesAnUnmigratedRootRequest(t *testing.T) {
	store, group := openTestGroup(t)
	rootDir := filepath.Join(store.Root, "inspection-group")
	var head grouprecord.GroupRequestRecord
	var migrated bool
	prove := func() (err error) {
		head, migrated, err = ProveGroupHead(t.Context(), store)
		return err
	}
	barriers, err := journaltest.WithBarriers(t, store, rootDir, prove)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || barriers.Count(rootDir) != 1 {
		t.Fatalf("proving read of an unproven root = %v with %d root barriers, want uncertain durability from the one proof", err, barriers.Count(rootDir))
	}
	if head != (grouprecord.GroupRequestRecord{}) || migrated {
		t.Fatalf("failed proof returned a head: %+v migrated=%t", head, migrated)
	}
	barriers, err = journaltest.WithBarriers(t, store, "", prove)
	if err != nil || barriers.Count(rootDir) != 1 {
		t.Fatalf("retry = %v with %d root barriers, want the repeated proof", err, barriers.Count(rootDir))
	}
	if head != group.Request() || migrated {
		t.Fatalf("proven head = %+v migrated=%t, want the root request", head, migrated)
	}
	// The report read stays passive.
	barriers, err = journaltest.WithBarriers(t, store, "", func() error {
		_, _, readErr := ReadGroupHead(t.Context(), store)
		return readErr
	})
	if err != nil || barriers.Total() != 0 {
		t.Fatalf("report read = %v with %d directory barriers, want none", err, barriers.Total())
	}
}

// The migration check stops or retires a supervisor because of the head it is
// handed, so it runs only over a proven head.
func TestMigrationCheckRunsOnlyOverAProvenHead(t *testing.T) {
	store := groupTestStore(t)
	group, err := OpenGroup(store, groupTestBinding())
	mustGroup(t, err)
	root := group.Request()
	mustGroup(t, group.Close())
	successor := root
	successor.Supervisor.Endpoint += ".successor"
	rootDir := filepath.Join(store.Root, "inspection-group")
	checks := 0
	open := func() error {
		migratedGroup, openErr := OpenGroupWithMigration(t.Context(), store, successor.Supervisor, func(ctx context.Context, legacy grouprecord.GroupRequestRecord) error {
			checks++
			if prepareErr := PrepareGroupMigration(ctx, store, legacy, successor); prepareErr != nil {
				return prepareErr
			}
			return CompleteGroupMigration(ctx, store, legacy, successor)
		})
		if openErr != nil {
			return openErr
		}
		return migratedGroup.Close()
	}
	if _, err = journaltest.WithBarriers(t, store, rootDir, open); !errors.Is(err, prooferr.ErrUncertainDurability) || checks != 0 {
		t.Fatalf("migration over an unproven head = %v after %d checks, want uncertain durability before any check", err, checks)
	}
	if _, err = journaltest.WithBarriers(t, store, "", open); err != nil || checks != 1 {
		t.Fatalf("retry = %v after %d checks, want one check and an open successor", err, checks)
	}
}

// A successor journal is written only behind a completed edge. A generation
// no edge publishes is refused before its directory exists.
func TestUnpublishedGenerationJournalIsNeverCreated(t *testing.T) {
	cases := map[string]func(*taskdir.Store, grouprecord.GroupRequestRecord) (*GroupJournal, error){
		"check that publishes nothing": func(store *taskdir.Store, successor grouprecord.GroupRequestRecord) (*GroupJournal, error) {
			return OpenGroupWithMigration(t.Context(), store, successor.Supervisor, func(context.Context, grouprecord.GroupRequestRecord) error { return nil })
		},
		"direct generation open": func(store *taskdir.Store, successor grouprecord.GroupRequestRecord) (*GroupJournal, error) {
			return OpenGroupGeneration(t.Context(), store, successor.Supervisor)
		},
	}
	for name, open := range cases {
		t.Run(name, func(t *testing.T) {
			store, group := openTestGroup(t)
			successor := group.Request()
			successor.Supervisor.Endpoint += ".successor"
			unpublished, err := open(store, successor)
			if unpublished != nil || !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("unpublished generation = %v, %v; want an evidence fault and no journal", unpublished, err)
			}
			successorDir := filepath.Join(store.Root, "inspection-group-"+grouprecord.GroupGeneration(successor.Supervisor))
			if _, statErr := os.Stat(successorDir); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("unpublished generation journal was created: %v", statErr)
			}
		})
	}
}

// Only a generation journal holding the head's own request stands witness
// that its edges were proven. A journal holding another request does not,
// even with a chain proof memo that matches the chain and that other request:
// the edge is proven as if the journal had never been created.
func TestForeignGenerationRequestIsNotAProofWitness(t *testing.T) {
	store, root, successor, rootDir, _ := publishedEdgeFixture(t)
	foreign := successor
	foreign.ParallelTasks++
	edges, reached, err := readMigrationChain(t.Context(), store, root, &successor)
	mustGroup(t, err)
	if !reached || len(edges) != 1 {
		t.Fatalf("fixture chain = %d edges, reached %t; want the one published edge", len(edges), reached)
	}
	memo, err := chainProofFor(store.RootID, root, edges)
	mustGroup(t, err)
	memo.RequestSHA256 = edgerecord.Digest(foreign)
	control, err := store.OpenInspectionGroupGenerationContext(t.Context(), grouprecord.GroupGeneration(successor.Supervisor), true)
	mustGroup(t, err)
	_, err = control.Put(groupRequestRecordName, foreign)
	mustGroup(t, err)
	_, err = control.Put(groupChainProofName, memo)
	mustGroup(t, errors.Join(err, control.Close()))

	barriers, err := journaltest.WithBarriers(t, store, rootDir, func() error {
		_, _, proveErr := ProveGroupHead(t.Context(), store)
		return proveErr
	})
	if !errors.Is(err, prooferr.ErrUncertainDurability) || barriers.Count(rootDir) != 1 {
		t.Fatalf("head behind a foreign generation request = %v with %d edge journal barriers, want uncertain durability from the one proof", err, barriers.Count(rootDir))
	}
}

// A claim replay finds a guard the first claim may have linked before a
// failed barrier. It is classified as already consumed only once the guard is
// proven; a failed proof is uncertain durability and yields no permit.
func TestClaimReplayIsClassifiedOnlyOverAProvenGuard(t *testing.T) {
	t.Run("group creation", func(t *testing.T) {
		store, group := openTestGroup(t)
		_, err := group.ClaimCreate(groupTestTime())
		mustGroup(t, err)
		journaltest.RequireProvenReplay(t, store, filepath.Join(store.Root, "inspection-group"), task.ErrAlreadySubmitted, func() (bool, error) {
			permit, claimErr := group.ClaimCreate(groupTestTime())
			return permit != nil, claimErr
		})
	})
}

// A migration proposal is derived from the request of the journal it is
// written in, so an existing request is proven before the proposal is linked.
func TestMigrationProposalIsWrittenOnlyOverAProvenRequest(t *testing.T) {
	store := groupTestStore(t)
	group, err := OpenGroup(store, groupTestBinding())
	mustGroup(t, err)
	root := group.Request()
	mustGroup(t, group.Close())
	successor := root
	successor.Supervisor.Endpoint += ".successor"
	rootDir := filepath.Join(store.Root, "inspection-group")
	// Opening the root journal for writing issues one barrier of its own.
	journaltest.RequireProofBeforeEffect(t, store, rootDir, 1, filepath.Join(rootDir, groupMigrationRecordName), func() error {
		return PrepareGroupMigration(t.Context(), store, root, successor)
	})
}

// A group journal whose saved request carries another binding is an evidence
// fault only once that request is proven. Opening the journal directory
// issues the first proof; the second is the one the verdict owes.
func TestChangedGroupBindingIsAnEvidenceFaultOnlyOnceProven(t *testing.T) {
	store := groupTestStore(t)
	binding := groupTestBinding()
	group, err := OpenGroup(store, binding)
	mustGroup(t, err)
	mustGroup(t, group.Close())
	changed := binding
	changed.ConfigDigest = taskdigest.ComputeSHA256([]byte("different-config"))
	journaltest.RequireVerdictOnlyOnceProven(t, store, filepath.Join(store.Root, "inspection-group"), 2, task.ErrEvidenceFault, func() error {
		reopened, openErr := OpenGroup(store, changed)
		if openErr == nil {
			mustGroup(t, reopened.Close())
		}
		return openErr
	})
}

// A completed migration edge that names another successor refuses a second
// completion only once the read that found it is proven. With that proof
// failing, completion returns the failed proof alone, never the changed-edge
// evidence fault beside it; the proven retry refuses.
func TestGroupMigrationRefusesAChangedEdgeOnlyOnceProven(t *testing.T) {
	store, root, successor, rootDir, _ := publishedEdgeFixture(t)
	other := successor
	other.Supervisor.Endpoint += ".other"
	fault := &journaltest.OneShotProof{Dir: rootDir}
	fault.Arm()
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	err := CompleteGroupMigration(t.Context(), store, root, other)
	if fault.Hits() != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("completion over an unproven changed edge = %v after %d failed proofs; want uncertain durability alone", err, fault.Hits())
	}
	store.SetFaultInjector(nil)
	if err = CompleteGroupMigration(t.Context(), store, root, other); !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("completion over the proven changed edge = %v; want the changed-edge evidence fault", err)
	}
}
