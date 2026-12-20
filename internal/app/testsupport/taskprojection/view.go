package taskprojection

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/continuationview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/manageduse"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordsnapshot"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskresumption "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Project func(*taskdir.Store, *taskdir.TaskDir, []string, commandcapture.Result) commandcapture.Result

// A task projection whose own bounded workspace view expires behind another
// holder of the workspace control lock has observed nothing about the
// workspace. It must stay undetermined and leave every task fact, including an
// offered continuation, unchanged.
func ExpiredView(t *testing.T, project Project) {
	store, resource, use := manageduse.New(t)
	manageduse.Seal(t, resource, use, manageduse.CaptureID)

	readable := resumableTaskProjection(store, use.Task)
	readable = project(store, use.Task, os.Environ(), readable)
	baseline := readable.Response.Workspace
	requireReadableNonretainedView(t, baseline)
	if readable.Response.Continuation.Resumable || readable.Response.Continuation.ContinueCommand != "" || readable.Response.Continuation.Reason != "managed workspace is "+baseline.State {
		t.Fatalf("proven nonretained description did not withhold continuation: %+v", readable.Response.Continuation)
	}
	records := recordsnapshot.Read(t, store.Root)

	releaseLock, lockReleased := holdWorkspaceControlLock(t, store, baseline.ID)
	contended := resumableTaskProjection(store, use.Task)
	before, envelope := contended, taskProjectionWithoutWorkspace(t, contended)
	contended = project(store, use.Task, os.Environ(), contended)
	requireLockStillHeld(t, lockReleased)
	requireUnobservedWorkspaceView(t, contended.Response.Workspace, baseline)
	if !contended.Response.Continuation.Resumable || contended.Response.Continuation.ContinueCommand == "" {
		t.Errorf("unknown workspace view revoked an offered continuation: %+v", contended.Response.Continuation)
	}
	requireSameTaskEnvelope(t, "contended", before, contended, envelope)
	recordsnapshot.RequireUnchanged(t, "contended view", store.Root, records)

	releaseLock()
	<-lockReleased
	later := resumableTaskProjection(store, use.Task)
	later = project(store, use.Task, os.Environ(), later)
	if !reflect.DeepEqual(later.Response.Workspace, baseline) || !reflect.DeepEqual(later.Response.Continuation, readable.Response.Continuation) {
		t.Errorf("released view differs from the uncontended view: %+v %+v", later.Response.Workspace, later.Response.Continuation)
	}
	recordsnapshot.RequireUnchanged(t, "released view", store.Root, records)
}

// resumableTaskProjection is a collect result for a budget-stopped turn that
// offers continuation, as tasklifecycle reports it before the workspace view.
func resumableTaskProjection(store *taskdir.Store, td *taskdir.TaskDir) commandcapture.Result {
	response := controlresponse.New("collect")
	response.RootID, response.TaskID = store.RootID, td.TaskID
	response.Status, response.Publication = string(taskresumption.ContinuationTimedOut), task.PublicationPending.String()
	response.Continuation = &controlresponse.Continuation{
		Resumable: true, Mode: string(providercontract.ContinuationNative), PredecessorID: td.TaskID,
		ContinueCommand: continuationview.Command(store.Root, td.TaskID, "", nil),
	}
	return commandcapture.Result{Response: response}
}

func requireReadableNonretainedView(t *testing.T, view *workspacedescription.Description) {
	t.Helper()
	if view == nil || view.Capture == nil || view.Capture.OperationID != manageduse.CaptureID || view.State == "retained" || view.State == "undetermined" {
		t.Fatalf("uncontended view was not this task's readable nonretained description: %+v", view)
	}
}

// requireUnobservedWorkspaceView checks that an expired view keeps only the
// workspace identity and typed cause it already knew, and invents nothing.
func requireUnobservedWorkspaceView(t *testing.T, got, baseline *workspacedescription.Description) {
	t.Helper()
	if got == nil {
		t.Fatal("managed task lost its workspace projection")
	}
	if got.ID != baseline.ID || got.Isolation != baseline.Isolation || got.ReasonCode != "workspace_load_timed_out" {
		t.Errorf("expired view lost its identity or typed cause: %+v", got)
	}
	if got.State != "undetermined" || got.EvidenceState != "unknown" || got.NextAction != "watch_workspace" {
		t.Errorf("own expired view reported state=%q next=%q evidence=%q; want undetermined/watch_workspace/unknown", got.State, got.NextAction, got.EvidenceState)
	}
	if got.Path != "" || got.CanonicalCwd != "" || got.SourceRoot != "" || got.Capture != nil || len(got.Artifacts) != 0 {
		t.Errorf("unobserved workspace view invented evidence: %+v", got)
	}
}

func requireLockStillHeld(t *testing.T, released <-chan struct{}) {
	t.Helper()
	select {
	case <-released:
		t.Fatal("control lock holder finished before the view returned")
	default:
	}
}

func requireSameTaskEnvelope(t *testing.T, stage string, baseline, observed commandcapture.Result, envelope string) {
	t.Helper()
	if observed.Code != baseline.Code || fmt.Sprint(observed.Err) != fmt.Sprint(baseline.Err) || taskProjectionWithoutWorkspace(t, observed) != envelope {
		t.Errorf("%s workspace view changed the task envelope: code=%d err=%v response=%s", stage, observed.Code, observed.Err, taskProjectionWithoutWorkspace(t, observed))
	}
}

func taskProjectionWithoutWorkspace(t *testing.T, result commandcapture.Result) string {
	t.Helper()
	response := result.Response
	response.Workspace = nil
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// holdWorkspaceControlLock holds the workspace control lock from another
// handle until release is called. Cleanup releases and joins the holder even
// when the test stops early.
func holdWorkspaceControlLock(t *testing.T, store *taskdir.Store, workspaceID string) (release func(), released <-chan struct{}) {
	t.Helper()
	control, err := store.OpenWorkspace(t.Context(), workspaceID, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	entered, releaseLock, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(releaseLock) }) }
	var lockErr error
	go func() {
		defer close(finished)
		lockErr = control.WithLock(t.Context(), func(*taskdir.ControlTransaction) error {
			close(entered)
			<-releaseLock
			return nil
		})
	}()
	t.Cleanup(func() {
		release()
		<-finished
		if lockErr != nil {
			t.Error(lockErr)
		}
	})
	select {
	case <-entered:
	case <-finished:
		t.Fatalf("workspace control lock was not held: %v", lockErr)
	}
	return release, finished
}
