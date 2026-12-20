package fixtureturn

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/claudestream"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recheckrecords"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/earlyclose"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"

	"github.com/hishamkaram/delegation-layer/internal/config"
	claudecontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	claudeidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	"github.com/hishamkaram/delegation-layer/internal/task"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// TestSealFixtureEvidenceRunsTheTurnInsideTheRecordedStart observes the
// canonical fixture lifecycle through the real store. The turn runs once,
// after the start is recorded and before any seal or outcome, under the held
// lease that can still record the session. A failing turn ends without a seal and
// still releases the start lease, exactly as a completed turn does.
func TestSealFixtureEvidenceRunsTheTurnInsideTheRecordedStart(t *testing.T) {
	for _, failing := range []bool{false, true} {
		t.Run(fmt.Sprintf("failing turn=%t", failing), func(t *testing.T) {
			requireFixtureTurnLifecycle(t, failing)
		})
	}
}

func requireFixtureTurnLifecycle(t *testing.T, failing bool) {
	t.Helper()
	reference := claudecontract.ReferenceForMode(config.ModeReadOnly)
	store, err := taskdir.InitStoreWithPredicates(filepath.Join(t.TempDir(), "state"), nativecatalog.New().Registry())
	if err != nil {
		t.Fatal(err)
	}
	// Each closer is registered the moment its handle is acquired; cleanups
	// run in reverse, so the task closes before its store.
	earlyclose.Register(t, "store", store)
	taskID := strings.Repeat("d", 32)
	td := recheckrecords.Create(t, store, taskID, recheckrecords.Source{Provider: claudecontract.Provider, Reference: reference})
	earlyclose.Register(t, "task", td)
	session, err := claudeidentity.FreshSessionID(store.RootID, taskID)
	if err != nil {
		t.Fatal(err)
	}
	turnErr := errors.New("fixture turn failed")
	turns := 0
	outcome, err := Seal(td, reference, claudestream.Plain(session, config.ModeReadOnly, "principal answer"), func() error {
		turns++
		if insideErr := requireTurnInsideStart(td); insideErr != nil {
			return insideErr
		}
		if recordErr := td.RecordProviderIdentity(tasksession.SessionIdentity{Provider: claudecontract.Provider, ConversationID: session}); recordErr != nil || failing {
			return errors.Join(recordErr, turnErr)
		}
		return nil
	})
	switch {
	case turns != 1:
		t.Fatalf("turn ran %d times", turns)
	case failing && (!errors.Is(err, turnErr) || outcome != nil):
		t.Fatalf("failing turn outcome=%+v err=%v, want only the turn failure", outcome, err)
	case !failing && (err != nil || outcome == nil || outcome.Verdict != task.VerdictCommitted):
		t.Fatalf("completed turn outcome=%+v err=%v, want committed", outcome, err)
	}
	requireFixtureTurnEnded(t, td, !failing)
}

// requireFixtureTurnEnded requires the start lease released and the seal and
// outcome present exactly when the turn completed.
func requireFixtureTurnEnded(t *testing.T, td *taskdir.TaskDir, sealed bool) {
	t.Helper()
	if inspection, err := td.Inspect(); err != nil || inspection.SealExists != sealed || inspection.OutcomeExists != sealed {
		t.Fatalf("after the turn: inspection=%+v err=%v, want sealed=%t", inspection, err, sealed)
	}
	if released, err := td.RunnerLeaseReleased(); err != nil || !released {
		t.Fatalf("start lease released=%t err=%v after the turn ended", released, err)
	}
}

// requireTurnInsideStart reports a turn that is not running under the held
// start lease after the start was recorded and before any seal or outcome.
func requireTurnInsideStart(td *taskdir.TaskDir) error {
	inspection, err := td.Inspect()
	if err != nil {
		return err
	}
	released, err := td.RunnerLeaseReleased()
	if err != nil {
		return err
	}
	if released || !inspection.StartedExists || inspection.SealExists || inspection.OutcomeExists {
		return errors.New("turn ran outside the held, recorded, unsealed start")
	}
	return nil
}
