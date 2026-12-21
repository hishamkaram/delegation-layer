package group

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/inspection/group/internal/edgerecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/testutil/journaltest"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestOpenGroupWithMigrationCreatesSuccessorWithoutRewritingLegacyEvidence(t *testing.T) {
	store := groupTestStore(t)
	legacyBinding := groupTestBinding()
	legacy, err := OpenGroup(store, legacyBinding)
	if err != nil {
		t.Fatal(err)
	}
	legacyRequest := legacy.Request()
	legacyBytes, err := os.ReadFile(filepath.Join(store.Root, "inspection-group", groupRequestRecordName))
	if err != nil {
		t.Fatal(err)
	}
	closeErr := legacy.Close()
	if closeErr != nil {
		t.Fatal(closeErr)
	}

	currentBinding := legacyBinding
	currentBinding.ConfigPath = "/private/delegation/pueue.yml"
	currentBinding.ConfigDigest = taskdigest.ComputeSHA256([]byte("private-config"))
	currentBinding.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("private-resolved-config"))
	currentBinding.Endpoint = "unix:///private/delegation/pueue.sock"
	checked := false
	successor := legacyRequest
	successor.Supervisor = currentBinding
	group, err := OpenGroupWithMigration(context.Background(), store, currentBinding, func(ctx context.Context, existing grouprecord.GroupRequestRecord) error {
		checked = true
		if existing != legacyRequest {
			t.Fatalf("migration checked the wrong legacy request: %+v / %+v", existing, legacyRequest)
		}
		// The check owns the transition and publishes its edge; a successor
		// journal exists only behind a completed edge.
		if prepareErr := PrepareGroupMigration(ctx, store, existing, successor); prepareErr != nil {
			return prepareErr
		}
		return CompleteGroupMigration(ctx, store, existing, successor)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { mustGroup(t, group.Close()) }()
	if !checked {
		t.Fatal("migration did not inspect the legacy supervisor")
	}
	if group.Name() != contract.GroupForRoot(store.RootID) || group.Request().Supervisor != currentBinding {
		t.Fatalf("successor group lost current identity: %+v", group.Request())
	}

	gotLegacy, err := os.ReadFile(filepath.Join(store.Root, "inspection-group", groupRequestRecordName))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotLegacy, legacyBytes) {
		t.Fatalf("migration rewrote legacy request: before=%q after=%q", legacyBytes, gotLegacy)
	}
	variantPath := filepath.Join(store.Root, "inspection-group-"+grouprecord.GroupGeneration(currentBinding), groupRequestRecordName)
	if _, err := os.Stat(variantPath); err != nil {
		t.Fatalf("successor request was not persisted: %v", err)
	}
}

func TestOpenGroupWithMigrationRefusesActiveLegacyWork(t *testing.T) {
	store := groupTestStore(t)
	legacyBinding := groupTestBinding()
	legacy, err := OpenGroup(store, legacyBinding)
	if err != nil {
		t.Fatal(err)
	}
	closeErr := legacy.Close()
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	currentBinding := legacyBinding
	currentBinding.ConfigDigest = taskdigest.ComputeSHA256([]byte("different-config"))
	currentBinding.Endpoint = "unix:///private/delegation/pueue.sock"
	_, err = OpenGroupWithMigration(context.Background(), store, currentBinding, func(context.Context, grouprecord.GroupRequestRecord) error {
		return grouprecord.ErrGroupMigrationBusy
	})
	if !errors.Is(err, grouprecord.ErrGroupMigrationBusy) {
		t.Fatalf("active legacy work was not refused: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(store.Root, "inspection-group-"+grouprecord.GroupGeneration(currentBinding))); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("migration created successor after refusal: %v", statErr)
	}
}

func TestReadGroupHeadRejectsIncompleteJournal(t *testing.T) {
	store := groupTestStore(t)
	group, err := OpenGroup(store, groupTestBinding())
	if err != nil {
		t.Fatal(err)
	}
	if err := group.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(store.Root, "inspection-group", groupRequestRecordName)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadGroupHead(context.Background(), store); !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("incomplete inspection journal was treated as absent: %v", err)
	}
}

func TestOpenGroupWithMigrationFollowsSuccessiveGenerations(t *testing.T) {
	store := groupTestStore(t)
	legacyBinding := groupTestBinding()
	legacy, err := OpenGroup(store, legacyBinding)
	if err != nil {
		t.Fatal(err)
	}
	legacyRequest := legacy.Request()
	if closeErr := legacy.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}

	firstBinding := legacyBinding
	firstBinding.ConfigPath = "/private/delegation/pueue-first.yml"
	firstBinding.ConfigDigest = taskdigest.ComputeSHA256([]byte("first-config"))
	firstBinding.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("first-resolved"))
	firstBinding.Endpoint = "unix:///private/delegation/pueue-first.sock"
	firstSuccessor := legacyRequest
	firstSuccessor.Supervisor = firstBinding
	first, err := OpenGroupWithMigration(context.Background(), store, firstBinding, func(ctx context.Context, existing grouprecord.GroupRequestRecord) error {
		if existing != legacyRequest {
			t.Fatalf("first migration started from the wrong generation: %+v / %+v", existing, legacyRequest)
		}
		if prepareErr := PrepareGroupMigration(ctx, store, existing, firstSuccessor); prepareErr != nil {
			return prepareErr
		}
		return CompleteGroupMigration(ctx, store, existing, firstSuccessor)
	})
	if err != nil {
		t.Fatal(err)
	}
	if closeErr := first.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}

	secondBinding := firstBinding
	secondBinding.ConfigPath = "/private/delegation/pueue-second.yml"
	secondBinding.ConfigDigest = taskdigest.ComputeSHA256([]byte("second-config"))
	secondBinding.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("second-resolved"))
	secondBinding.Endpoint = "unix:///private/delegation/pueue-second.sock"
	secondSuccessor := firstSuccessor
	secondSuccessor.Supervisor = secondBinding
	second, err := OpenGroupWithMigration(context.Background(), store, secondBinding, func(ctx context.Context, existing grouprecord.GroupRequestRecord) error {
		if existing != firstSuccessor {
			t.Fatalf("second migration did not follow the chain: %+v / %+v", existing, firstSuccessor)
		}
		if prepareErr := PrepareGroupMigration(ctx, store, existing, secondSuccessor); prepareErr != nil {
			return prepareErr
		}
		return CompleteGroupMigration(ctx, store, existing, secondSuccessor)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { mustGroup(t, second.Close()) }()
	if second.Request().Supervisor != secondBinding {
		t.Fatalf("second migration lost the newest supervisor: %+v", second.Request())
	}
	if _, err := os.Stat(filepath.Join(store.Root, "inspection-group-"+grouprecord.GroupGeneration(secondBinding))); err != nil {
		t.Fatalf("second successor journal was not created: %v", err)
	}
}

func TestPrepareMigrationMaterializesMissingIntermediateGeneration(t *testing.T) {
	store := groupTestStore(t)
	legacyBinding := groupTestBinding()
	legacy, err := OpenGroup(store, legacyBinding)
	if err != nil {
		t.Fatal(err)
	}
	legacyRequest := legacy.Request()
	if closeErr := legacy.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}

	firstSuccessor := legacyRequest
	firstSuccessor.Supervisor.Endpoint = "unix:///private/delegation/first.sock"
	firstSuccessor.Supervisor.ConfigDigest = taskdigest.ComputeSHA256([]byte("first-config"))
	publishTestGroupMigration(t, store, legacyRequest, firstSuccessor)
	firstGeneration := filepath.Join(store.Root, "inspection-group-"+grouprecord.GroupGeneration(firstSuccessor.Supervisor))
	if removeErr := os.RemoveAll(firstGeneration); removeErr != nil {
		t.Fatal(removeErr)
	}

	secondSuccessor := firstSuccessor
	secondSuccessor.Supervisor.Endpoint = "unix:///private/delegation/second.sock"
	secondSuccessor.Supervisor.ConfigDigest = taskdigest.ComputeSHA256([]byte("second-config"))
	second, err := OpenGroupWithMigration(context.Background(), store, secondSuccessor.Supervisor, func(ctx context.Context, existing grouprecord.GroupRequestRecord) error {
		if existing != firstSuccessor {
			t.Fatalf("migration did not recover the missing intermediate head: %+v / %+v", existing, firstSuccessor)
		}
		if migrationErr := PrepareGroupMigration(ctx, store, existing, secondSuccessor); migrationErr != nil {
			return migrationErr
		}
		return CompleteGroupMigration(ctx, store, existing, secondSuccessor)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { mustGroup(t, second.Close()) }()
	if _, err := os.Stat(filepath.Join(firstGeneration, groupRequestRecordName)); err != nil {
		t.Fatalf("missing intermediate generation was not materialized: %v", err)
	}
}

func TestGroupMigrationMarkersAreIdempotentAndBindingScoped(t *testing.T) {
	store := groupTestStore(t)
	legacyBinding := groupTestBinding()
	legacy, err := OpenGroup(store, legacyBinding)
	if err != nil {
		t.Fatal(err)
	}
	legacyRequest := legacy.Request()
	if closeErr := legacy.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}

	currentBinding := legacyBinding
	currentBinding.ConfigPath = "/private/delegation/pueue.yml"
	currentBinding.ConfigDigest = taskdigest.ComputeSHA256([]byte("private-config"))
	currentBinding.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("private-resolved-config"))
	currentBinding.Endpoint = "unix:///private/delegation/pueue.sock"
	successor := legacyRequest
	successor.Supervisor = currentBinding
	if prepareErr := PrepareGroupMigration(context.Background(), store, legacyRequest, successor); prepareErr != nil {
		t.Fatal(prepareErr)
	}
	requireGroupMigrationComplete(t, store, legacyRequest, successor, false)
	requireCompletedGroupMigration(t, store, false)
	if completeErr := CompleteGroupMigration(context.Background(), store, legacyRequest, successor); completeErr != nil {
		t.Fatal(completeErr)
	}
	requireGroupMigrationComplete(t, store, legacyRequest, successor, true)
	requireCompletedGroupMigration(t, store, true)
	if replayErr := PrepareGroupMigration(context.Background(), store, legacyRequest, successor); replayErr != nil {
		t.Fatalf("identical migration replay failed: %v", replayErr)
	}
	changed := successor
	changed.Supervisor.Endpoint += ".changed"
	requireGroupMigrationComplete(t, store, legacyRequest, changed, false)
}

func TestCompleteGroupMigrationRequiresExactPreparedEdge(t *testing.T) {
	store, group := openTestGroup(t)
	legacy := group.Request()
	mustGroup(t, group.Close())

	first := legacy
	first.Supervisor.Endpoint += ".first"
	second := legacy
	second.Supervisor.Endpoint += ".second"

	if err := CompleteGroupMigration(t.Context(), store, legacy, first); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unprepared edge completed: %v", err)
	}
	mustGroup(t, PrepareGroupMigration(t.Context(), store, legacy, first))
	if err := CompleteGroupMigration(t.Context(), store, legacy, second); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("different prepared edge completed: %v", err)
	}
	mustGroup(t, CompleteGroupMigration(t.Context(), store, legacy, first))
	requireGroupMigrationComplete(t, store, legacy, first, true)
	requireGroupMigrationComplete(t, store, legacy, second, false)
}

func TestGroupMigrationCompletePropagatesCorruptMarker(t *testing.T) {
	store := groupTestStore(t)
	legacy, err := OpenGroup(store, groupTestBinding())
	if err != nil {
		t.Fatal(err)
	}
	legacyRequest := legacy.Request()
	err = legacy.Close()
	if err != nil {
		t.Fatal(err)
	}
	successor := legacyRequest
	successor.Supervisor.Endpoint += ".successor"
	publishTestGroupMigration(t, store, legacyRequest, successor)
	marker := filepath.Join(store.Root, "inspection-group", groupMigrationDoneName)
	err = os.WriteFile(marker, []byte("{"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	complete, err := GroupMigrationComplete(context.Background(), store, legacyRequest, successor)
	if err == nil || complete {
		t.Fatalf("corrupt migration marker was treated as absent: complete=%t err=%v", complete, err)
	}
}

func TestPrepareGroupMigrationKeepsSuccessivePendingSuccessorsReversible(t *testing.T) {
	store := groupTestStore(t)
	legacyBinding := groupTestBinding()
	legacy, err := OpenGroup(store, legacyBinding)
	if err != nil {
		t.Fatal(err)
	}
	legacyRequest := legacy.Request()
	if closeErr := legacy.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}

	first := legacyRequest
	first.Supervisor.Endpoint = "unix:///private/delegation/first.sock"
	first.Supervisor.ConfigDigest = taskdigest.ComputeSHA256([]byte("first-config"))
	second := first
	second.Supervisor.Endpoint = "unix:///private/delegation/second.sock"
	second.Supervisor.ConfigDigest = taskdigest.ComputeSHA256([]byte("second-config"))
	if prepareErr := PrepareGroupMigration(context.Background(), store, legacyRequest, first); prepareErr != nil {
		t.Fatal(prepareErr)
	}
	if prepareErr := PrepareGroupMigration(context.Background(), store, legacyRequest, second); prepareErr != nil {
		t.Fatalf("changed pending successor wedged migration: %v", prepareErr)
	}
	if _, statErr := os.Stat(filepath.Join(store.Root, "inspection-group", edgerecord.PendingName(edgerecord.Digest(second)))); statErr != nil {
		t.Fatalf("successive pending marker was not retained: %v", statErr)
	}
	proposals, readErr := PreparedGroupMigrationSuccessors(t.Context(), store)
	if readErr != nil || len(proposals) != 2 {
		t.Fatalf("primary and alternate proposals were not both observed: %+v %v", proposals, readErr)
	}
	want := map[supervisorref.SupervisorRef]bool{first.Supervisor: true, second.Supervisor: true}
	for _, proposal := range proposals {
		delete(want, proposal)
	}
	if len(want) != 0 {
		t.Fatalf("proposal reader missed prepared successors: %+v", want)
	}
	if completeErr := CompleteGroupMigration(context.Background(), store, legacyRequest, second); completeErr != nil {
		t.Fatal(completeErr)
	}
	complete, err := GroupMigrationComplete(context.Background(), store, legacyRequest, second)
	if err != nil || !complete {
		t.Fatalf("successive pending marker did not complete: %t %v", complete, err)
	}
}

func requireGroupMigrationComplete(t *testing.T, store *taskdir.Store, legacy, successor grouprecord.GroupRequestRecord, want bool) {
	t.Helper()
	complete, err := GroupMigrationComplete(context.Background(), store, legacy, successor)
	if err != nil || complete != want {
		t.Fatalf("migration completion=%t, want %t: %v", complete, want, err)
	}
}

func requireCompletedGroupMigration(t *testing.T, store *taskdir.Store, want bool) {
	t.Helper()
	complete, err := HasCompletedGroupMigration(context.Background(), store)
	if err != nil || complete != want {
		t.Fatalf("completed lifecycle marker=%t, want %t: %v", complete, want, err)
	}
}

func publishTestGroupMigration(t *testing.T, store *taskdir.Store, legacy, successor grouprecord.GroupRequestRecord) {
	t.Helper()
	mustGroup(t, PrepareGroupMigration(t.Context(), store, legacy, successor))
	mustGroup(t, CompleteGroupMigration(t.Context(), store, legacy, successor))
}

// A replayed prepare or complete reports its marker only once that marker is
// proven: the first attempt may have linked it before a failed barrier.
func TestMigrationMarkerReplayProvesTheExistingMarker(t *testing.T) {
	replays := map[string]struct {
		replay func(context.Context, *taskdir.Store, grouprecord.GroupRequestRecord, grouprecord.GroupRequestRecord) error
		// openBarriers is how many barriers of the journal directory its
		// opening issues before the transaction reads any record.
		openBarriers int
	}{
		"prepare":  {replay: PrepareGroupMigration, openBarriers: 1},
		"complete": {replay: CompleteGroupMigration},
	}
	for name, tc := range replays {
		t.Run(name, func(t *testing.T) {
			store, root, successor, rootDir, _ := publishedEdgeFixture(t)
			fault := &journaltest.Barriers{FailDir: rootDir, FailAfter: tc.openBarriers}
			_, err := journaltest.WithInjectedBarriers(t, store, fault, func() error {
				return tc.replay(t.Context(), store, root, successor)
			})
			if !errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("replay over an unproven marker = %v, want uncertain durability", err)
			}
			barriers, err := journaltest.WithBarriers(t, store, "", func() error {
				return tc.replay(t.Context(), store, root, successor)
			})
			if want := tc.openBarriers + 1; err != nil || barriers.Count(rootDir) != want {
				t.Fatalf("replay retry = %v with %d marker journal barriers, want %d", err, barriers.Count(rootDir), want)
			}
		})
	}
}

// Completing a prepared edge writes a record derived from the prepare
// marker, so that marker is proven before the completion is linked.
func TestCompletionProvesThePreparedMarkerBeforeWriting(t *testing.T) {
	store := groupTestStore(t)
	group, err := OpenGroup(store, groupTestBinding())
	mustGroup(t, err)
	root := group.Request()
	mustGroup(t, group.Close())
	successor := root
	successor.Supervisor.Endpoint += ".successor"
	mustGroup(t, PrepareGroupMigration(t.Context(), store, root, successor))
	rootDir := filepath.Join(store.Root, "inspection-group")

	_, err = journaltest.WithBarriers(t, store, rootDir, func() error {
		return CompleteGroupMigration(t.Context(), store, root, successor)
	})
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("completion over an unproven prepare marker = %v, want uncertain durability", err)
	}
	if _, statErr := os.Stat(filepath.Join(rootDir, groupMigrationDoneName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("completion was written from an unproven prepare marker: %v", statErr)
	}
	mustGroup(t, CompleteGroupMigration(t.Context(), store, root, successor))
	requireGroupMigrationComplete(t, store, root, successor, true)
}

// Completing an edge prepared as an alternate proposal writes a record
// derived from that alternate marker, so the alternate marker is proven
// before the completion is linked: a failed barrier is uncertain durability,
// no completion is written, and a retry repeats the proof. The proof owed
// before the write is attempted once: the transaction keeps the failed proof
// and returns it at the end without another barrier.
func TestCompletionProvesTheAlternateMarkerBeforeWriting(t *testing.T) {
	store := groupTestStore(t)
	group, err := OpenGroup(store, groupTestBinding())
	mustGroup(t, err)
	root := group.Request()
	mustGroup(t, group.Close())
	primary, alternate := root, root
	primary.Supervisor.Endpoint += ".primary"
	alternate.Supervisor.Endpoint += ".alternate"
	mustGroup(t, PrepareGroupMigration(t.Context(), store, root, primary))
	mustGroup(t, PrepareGroupMigration(t.Context(), store, root, alternate))
	rootDir := filepath.Join(store.Root, "inspection-group")
	record, err := edgerecord.New(store.RootID, root, alternate)
	mustGroup(t, err)
	if _, statErr := os.Stat(filepath.Join(rootDir, edgerecord.PendingName(record.SuccessorSHA256))); statErr != nil {
		t.Fatalf("fixture did not prepare the edge as an alternate proposal: %v", statErr)
	}

	barriers, err := journaltest.WithBarriers(t, store, rootDir, func() error {
		return CompleteGroupMigration(t.Context(), store, root, alternate)
	})
	if !errors.Is(err, prooferr.ErrUncertainDurability) || barriers.Count(rootDir) != 1 {
		t.Fatalf("completion over an unproven alternate marker = %v with %d marker journal barriers, want uncertain durability from the one proof owed before the write", err, barriers.Count(rootDir))
	}
	if _, statErr := os.Stat(filepath.Join(rootDir, groupMigrationDoneName)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("completion was written from an unproven alternate marker: %v", statErr)
	}
	barriers, err = journaltest.WithBarriers(t, store, "", func() error {
		return CompleteGroupMigration(t.Context(), store, root, alternate)
	})
	if err != nil || barriers.Count(rootDir) != 1 {
		t.Fatalf("completion retry = %v with %d marker journal barriers, want the repeated proof", err, barriers.Count(rootDir))
	}
	requireGroupMigrationComplete(t, store, root, alternate, true)
}
