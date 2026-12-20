package taskprojection

import (
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/manageduse"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordsnapshot"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func PublicDeadline(t *testing.T, observe func(commandinput.Values) commandcapture.Result) {
	store, use := newCommittedManagedTask(t)
	arguments := commandinput.Values{Root: store.Root, TaskID: use.Task.TaskID}

	baseline := observe(arguments)
	requireCommittedTaskEnvelope(t, baseline)
	view := baseline.Response.Workspace
	requireReadableNonretainedView(t, view)
	if continuation := baseline.Response.Continuation; continuation != nil && continuation.Resumable {
		t.Fatalf("nonretained workspace offered continuation: %+v", continuation)
	}
	// Measure observational immutability after the first observation has
	// initialized the canonical use-owner lease it shares with later ones.
	records := recordsnapshot.Read(t, store.Root)
	envelope := taskProjectionWithoutWorkspace(t, baseline)

	releaseLock, lockReleased := holdWorkspaceControlLock(t, store, view.ID)
	contended := observe(arguments)
	requireLockStillHeld(t, lockReleased)
	requireUnobservedWorkspaceView(t, contended.Response.Workspace, view)
	requireSameTaskEnvelope(t, "contended", baseline, contended, envelope)
	recordsnapshot.RequireUnchanged(t, "contended observation", store.Root, records)

	releaseLock()
	<-lockReleased
	recovered := observe(arguments)
	if !reflect.DeepEqual(recovered.Response.Workspace, view) {
		t.Errorf("released view differs from the baseline: %+v", recovered.Response.Workspace)
	}
	requireSameTaskEnvelope(t, "recovered", baseline, recovered, envelope)
	recordsnapshot.RequireUnchanged(t, "recovered observation", store.Root, records)
}

// newCommittedManagedTask publishes the task's committed outcome through the
// canonical fixture predicate and then seals its own workspace capture, so
// later public observations have no pending collection or capture work.
func newCommittedManagedTask(t *testing.T) (*taskdir.Store, manageduse.Use) {
	t.Helper()
	store, resource, use := manageduse.New(t)
	if _, err := fixtureturn.Seal(use.Task, predicateref.FixturePredicateRef(), "answer\n", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	manageduse.Seal(t, resource, use, manageduse.CaptureID)
	return store, use
}

func requireCommittedTaskEnvelope(t *testing.T, result commandcapture.Result) {
	t.Helper()
	if result.Code != 0 || result.Err != nil || result.Response.Publication != task.PublicationCommitted.String() || result.Response.Outcome == nil || result.Response.Payload == nil {
		t.Fatalf("committed baseline: code=%d err=%v publication=%q", result.Code, result.Err, result.Response.Publication)
	}
}
