package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/manageduse"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pathrecording"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"

	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"

	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

// wakeEnvironmentTask records a stop before any provider launch, with a managed
// workspace use still awaiting capture. The capture helper is created but not
// submitted, so the next task observation wakes and submits it. The fake
// supervisor never runs the job, so no guardian completion races submission.
type wakeEnvironmentTask struct {
	store    *taskdir.Store
	td       *taskdir.TaskDir
	resource *workspaceresource.Resource
	capture  string
	addPath  string
}

func newWakeEnvironmentTask(t *testing.T) wakeEnvironmentTask {
	t.Helper()
	owner := componentfixture.New(t, componentfixture.Finite)
	store, err := taskdir.InitStore(owner.Root())
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	resource := resourcefixture.NewResourceInStore(t, store)
	use := manageduse.InStore(t, store, resource)
	// Request a durable stop before launch; observation still has to prove closure.
	stop, err := use.Task.PrepareStop(strings.Repeat("a", 32), "user", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = stop.Release(); err != nil {
		t.Fatal(err)
	}
	binding := pathrecording.Bind(t, owner, store)
	worker := applaunch.Executable(t)
	request := workspace.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, OperationID: manageduse.CaptureID,
		WorkspaceID: resource.Request().WorkspaceID, Kind: workspace.OperationCapture, Subject: use.Subject,
		Deadline:         time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano),
		WorkerExecutable: worker, ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1, Supervisor: binding,
	}
	operation, err := workspaceoperation.OpenOperation(t.Context(), store, request)
	if err != nil {
		t.Fatal(err)
	}
	err = resource.RecordOperation(t.Context(), request)
	if err == nil {
		_, err = resource.AssociateOperation(t.Context(), obligationrecord.CapturePurpose(use.Reservation.Sequence), request)
	}
	if err = errors.Join(err, operation.Close()); err != nil {
		t.Fatal(err)
	}
	return wakeEnvironmentTask{store: store, td: use.Task, resource: resource, capture: request.OperationID, addPath: filepath.Join(filepath.Dir(binding.ConfigPath), "capture-add-path")}
}

func (f wakeEnvironmentTask) arguments() Arguments {
	return Arguments{Values: commandinput.Values{Root: f.store.Root, TaskID: f.td.TaskID}}
}

// requireSubmitted returns the PATH the capture submission's queue add saw
// after proving the submission was recorded and no wake failure was reported.
func (f wakeEnvironmentTask) requireSubmitted(t *testing.T, stage string, view *workspacedescription.Description) string {
	t.Helper()
	recorded, err := os.ReadFile(f.addPath)
	if err != nil {
		t.Fatalf("%s did not reach the capture queue add: %v", stage, err)
	}
	operation, err := workspaceoperation.LoadOperation(t.Context(), f.store, f.capture)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := operation.Receipt(t.Context())
	if err = errors.Join(err, operation.Close()); err != nil || receipt.NumericTaskID != 9 {
		t.Fatalf("%s did not record the capture submission: %+v, %v", stage, receipt, err)
	}
	if view == nil || strings.HasPrefix(view.ReasonCode, "workspace_wake_") {
		t.Fatalf("%s reported a wake failure after submission: %+v", stage, view)
	}
	return string(recorded)
}

func (f wakeEnvironmentTask) requireNotSubmitted(t *testing.T, stage string) {
	t.Helper()
	if _, err := os.Stat(f.addPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s reached a queue add: %v", stage, err)
	}
	operation, err := workspaceoperation.LoadOperation(t.Context(), f.store, f.capture)
	if err != nil {
		t.Fatal(err)
	}
	_, err = operation.Receipt(t.Context())
	if closeErr := operation.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if !task.RecordAbsent(err) {
		t.Fatalf("%s recorded a capture submission: %v", stage, err)
	}
}

func TestManagedTaskStatusWakeSubmitsCaptureInCallerEnvironment(t *testing.T) {
	fixture := newWakeEnvironmentTask(t)
	environment, selected, _ := pathrecording.Select(t)
	var stdout, stderr bytes.Buffer
	responseclock.Run(t, func() int {
		return Run([]string{"status", fixture.td.TaskID, "--root", fixture.store.Root, "--json"}, &stdout, &stderr, Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: environment})
	})
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("status response %q: %v (stderr %q)", stdout.String(), err, stderr.String())
	}
	if path := fixture.requireSubmitted(t, "status", response.Workspace); path != selected {
		t.Fatalf("status capture submission PATH = %q, want selected %q", path, selected)
	}
}

func TestManagedTaskCollectWakeUsesCapturedEnvironmentCopy(t *testing.T) {
	fixture := newWakeEnvironmentTask(t)
	environment, selected, ambient := pathrecording.Select(t)
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: environment}.storeDependencies()
	environment[len(environment)-1] = "PATH=" + ambient
	result := responseclock.Run(t, func() commandResult { return collect(fixture.arguments(), deps) })
	if path := fixture.requireSubmitted(t, "collect", result.response.Workspace); path != selected {
		t.Fatalf("collect capture submission PATH = %q, want captured %q", path, selected)
	}
}

func TestManagedTaskWakeRejectsUncapturedEnvironmentBeforeSubmission(t *testing.T) {
	fixture := newWakeEnvironmentTask(t)
	pathrecording.Select(t)
	result := status(fixture.arguments(), Dependencies{ResourceChecker: resourcecheck.Clear()})
	view := result.response.Workspace
	if view == nil || view.ReasonCode != "workspace_wake_evidence_fault" || view.NextAction != "stop_and_report" {
		t.Fatalf("uncaptured wake environment was not an evidence fault: %+v", view)
	}
	fixture.requireNotSubmitted(t, "uncaptured status")

	unmanaged, _ := lifecyclefixture.NewAppTaskInStore(t, fixture.store, strings.Repeat("9", 32), false, nil)
	t.Cleanup(func() {
		if closeErr := unmanaged.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	plain := status(Arguments{Values: commandinput.Values{Root: fixture.store.Root, TaskID: unmanaged.TaskID}}, Dependencies{ResourceChecker: resourcecheck.Clear()})
	if plain.response.Workspace != nil {
		t.Fatalf("task without a managed workspace gained a workspace view: %+v", plain.response.Workspace)
	}
}

// An explicit empty scope is a captured choice: the helper is still submitted,
// and the queue add sees no inherited PATH. The fixture shell may supply its
// own default, but never the ambient process PATH.
func TestManagedTaskWakeKeepsExplicitEmptyEnvironment(t *testing.T) {
	fixture := newWakeEnvironmentTask(t)
	_, _, ambient := pathrecording.Select(t)
	result := responseclock.Run(t, func() commandResult {
		return collect(fixture.arguments(), Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: []string{}}.storeDependencies())
	})
	ambientEntry, _, _ := strings.Cut(ambient, string(os.PathListSeparator))
	if path := fixture.requireSubmitted(t, "explicit empty collect", result.response.Workspace); strings.Contains(path, ambientEntry) {
		t.Fatalf("explicit empty environment fell back to the ambient PATH: %q", path)
	}
}
