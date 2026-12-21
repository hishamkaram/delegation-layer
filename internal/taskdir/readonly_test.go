package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/projectfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestReadOnlyOrdinaryCommittedResultUsesCanonicalEvidence(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	directory := executionfixture.WithAnswer(t, store.RootID, store.CreateTask, "ordinary committed answer")
	committed := executionfixture.Collect(t, directory.Collect)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	outcome, err := reader.ReadOrdinaryCommittedResultOutcomeContext(t.Context(), directory.TaskID)
	testassert.Must(t, err)
	if outcome.Verdict != task.VerdictCommitted || outcome.Payload != committed.Payload || outcome.EvidenceSHA256 != committed.EvidenceSHA256 {
		t.Fatalf("ordinary read changed committed evidence: %+v", outcome)
	}
	// The ordinary entry point must retain the same seal/manifest verification
	// as the existing guarded entry point, before any result bytes are opened.
	testassert.Must(t, os.WriteFile(filepath.Join(directory.Dir, "raw", "stderr"), []byte("changed evidence"), 0o600))
	outcome, err = reader.ReadOrdinaryCommittedResultOutcomeContext(t.Context(), directory.TaskID)
	if err == nil || outcome != nil {
		t.Fatalf("ordinary reader accepted corrupted committed evidence: outcome=%+v err=%v", outcome, err)
	}
}

func TestReadOnlyOrdinaryCommittedResultRejectsConnectorTasks(t *testing.T) {
	for _, kind := range []string{"gateway_origin", "context_only_successor"} {
		t.Run(kind, func(t *testing.T) {
			var store *Store
			var directory *TaskDir
			if kind == "gateway_origin" {
				store, directory, _, _ = workspacePreparedTask(t)
			} else {
				store = storefixture.Open(t, InitStore)
				directory, _ = projectfixture.PreparePath(t, store, store.RootID)
			}
			permit := executionfixture.Consume(t, directory.PrepareStart)
			t.Cleanup(func() { testassert.Must(t, permit.Release()) })
			testassert.Must(t, directory.RecordStarted(1))
			testassert.Must(t, directory.WriteRawFiles("connector committed answer", "diagnostic\n"))
			_, err := directory.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
			testassert.Must(t, err)
			testassert.Must(t, permit.Release())
			committed := executionfixture.Collect(t, directory.Collect)
			reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, reader.Close()) })
			guarded, err := reader.ReadCommittedResultOutcomeContext(t.Context(), directory.TaskID)
			testassert.Must(t, err)
			if guarded.Payload != committed.Payload {
				t.Fatal("guarded reader lost the committed payload")
			}
			ordinary, err := reader.ReadOrdinaryCommittedResultOutcomeContext(t.Context(), directory.TaskID)
			if !errors.Is(err, task.ErrRequestConflict) || ordinary != nil {
				t.Fatalf("connector task bypassed guards: outcome=%+v err=%v", ordinary, err)
			}
		})
	}
}
