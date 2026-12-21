package turnbaseline

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/baselinegit"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/finiteprofile"
	lineagefixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/lineage"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/scratchinventory"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
)

// A managed task whose prelaunch baseline cannot be settled is refused at the
// preflight boundary: the provider never starts and a replay cannot launch.
func ManagedTurnBaselineFailureRefusesProviderLaunch(t *testing.T, launch Launch) {
	store, original, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, original)
	td, req := createUnresolvableWorkspaceTask(t, store, original)
	profile := finiteprofile.Prepare(t, td, req)
	var starts atomic.Int32
	deps := Options{
		Environment: os.Environ(),
		ExecutionHooks: execution.Hooks{Start: func(command *exec.Cmd) error {
			starts.Add(1)
			return command.Start()
		}},
	}
	result := launch(store, td, req, profile, nil, deps)
	if starts.Load() != 0 {
		t.Fatalf("provider started %d times without a settled baseline", starts.Load())
	}
	if result.Response.Outcome == nil || result.Response.Publication != task.PublicationRejected.String() {
		t.Fatalf("refused baseline did not seal a rejected start: %+v", result.Response)
	}
	replay := launch(store, td, req, profile, nil, deps)
	if replay.Code == 0 || starts.Load() != 0 {
		t.Fatalf("replay after a refused baseline launched or succeeded: code=%d starts=%d", replay.Code, starts.Load())
	}
}

// W3a is exercised through runProvider, rather than by calling the baseline
// writer: removing its production preflight wiring must refuse this Start.
// The journal precedes the pin and a later capture re-pins, so the pin is
// proved at Start from the shim's observation inside the task's own launch.
func ManagedTurnBaselinePrecedesProviderStart(t *testing.T, launch Launch) {
	fixture := newNativeBaselineTask(t, launch)
	lineagefixture.Write(t, filepath.Join(fixture.registration.CheckoutPath, "lead.txt"), "Lead before launch\n")
	scratch := fixture.baselineTemp(t, fixture.lineage.Root)
	shim := baselinegit.Install(t, fixture.lineage.Root, fixture.baselineRef())
	owner := fixture.guardian(t, time.Minute)
	var baseline capturecontract.TurnBaseline
	deps := fixture.dependencies()
	deps.ExecutionHooks.Start = func(command *exec.Cmd) error {
		fixture.starts.Add(1)
		var err error
		baseline, err = fixture.resource.TurnBaseline(fixture.lineage.Scope.Context, fixture.turn.Reservation.Sequence)
		if err != nil {
			return fmt.Errorf("baseline must precede provider Start: %w", err)
		}
		if baseline.Subject != fixture.turn.Subject || baseline.ObservedHEAD != fixture.registration.BaseOID {
			return fmt.Errorf("baseline has another task or HEAD: %+v", baseline)
		}
		if err = shim.Pinned(baseline, "Lead before launch\n"); err != nil {
			return err
		}
		return command.Start()
	}
	result := fixture.run(owner.child, deps)
	if result.Code != 0 || result.Err != nil || result.Response.Publication != task.PublicationCommitted.String() || fixture.starts.Load() != 1 {
		t.Fatalf("managed launch: code=%d err=%v starts=%d response=%+v", result.Code, result.Err, fixture.starts.Load(), result.Response)
	}
	if err := owner.finish(t); err != nil {
		t.Fatalf("native guardian completion: %v", err)
	}
	assertBaselineWorkerExited(t, fixture.td)
	scratchinventory.RequireEmpty(t, scratch)
	capture := fixture.lineage.CaptureTurn(t, fixture.resource, fixture.turn)
	lineagefixture.AssertTurn(t, capture.Turn, capturecontract.TurnChanged, capturecontract.TurnUnchanged, capturecontract.TurnUnchanged)
	if capture.Turn.BaselineRef != baseline.Ref || capture.Turn.StartTreeOID != baseline.TreeOID {
		t.Fatalf("capture borrowed another baseline: %+v", capture.Turn)
	}
	lineagefixture.AssertArtifactBytes(t, fixture.lineage, capture, capturecontract.TurnNameStatusName, "A\x00"+baselineOddPath+"\x00A\x00turn.txt\x00")
	lineagefixture.AssertArtifactBytes(t, fixture.lineage, capture, capturecontract.CaptureNameStatusName, "A\x00lead.txt\x00A\x00"+baselineOddPath+"\x00A\x00turn.txt\x00")
	if content := fixture.lineage.GitIn(t, fixture.lineage.Main, "show", capture.TreeOID+":"+baselineOddPath); content != "brief" {
		t.Fatalf("cumulative snapshot lost odd-path file content: %q", content)
	}
}

func createUnresolvableWorkspaceTask(t *testing.T, store *taskdir.Store, original *taskdir.TaskDir) (*taskdir.TaskDir, *taskspec.TaskRecord) {
	t.Helper()
	request, metadata, err := original.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	clonedRequest, clonedMetadata := *request, *metadata
	clonedRequest.TaskID = strings.Repeat("d", 32)
	clonedMetadata.TaskID = clonedRequest.TaskID
	clonedRequest.Workspace = &taskworkspace.WorkspaceBinding{
		ID: strings.Repeat("e", 32), Reservation: 1,
		RequestSHA256: taskdigest.ComputeSHA256([]byte("missing workspace")), BudgetNanos: int64(time.Minute),
	}
	td, err := store.CreateTask(clonedRequest.TaskID, &clonedRequest, []byte("brief"), &clonedMetadata)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return td, &clonedRequest
}
