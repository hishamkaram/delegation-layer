package cleanup

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorrowfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/rowfixture"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// scriptedInspectionEvidence accepts every lifetime and answers custody by
// task ID, recording each custody call.
type scriptedInspectionEvidence struct {
	invalid map[string]bool
	// releaseOnPrepare makes a fault-free PrepareVerifiedLifetime release the
	// custody that AuthorizeInspectionRemoval later reports.
	releaseOnPrepare bool

	mu            sync.Mutex
	released      map[string]bool
	removalFaults map[string]error
	prepareFaults map[string]error
	calls         []string
}

func (e *scriptedInspectionEvidence) ValidateLifetime(_ context.Context, operation *inspectionop.Operation, _ string, _ queuestatus.Job) error {
	if e.invalid[operation.Request().TaskID] {
		return grouprecord.ErrGroupMigrationRequired
	}
	return nil
}

func (*scriptedInspectionEvidence) RecoverLifetime(context.Context, *inspectionop.Operation) error {
	return nil
}

func (*scriptedInspectionEvidence) RecordedTerminal(context.Context, *inspectionop.Operation) (bool, error) {
	return true, nil
}

func (e *scriptedInspectionEvidence) PrepareVerifiedLifetime(_ context.Context, operation *inspectionop.Operation) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	id := operation.Request().TaskID
	e.calls = append(e.calls, "prepare:"+id)
	fault := e.prepareFaults[id]
	if e.releaseOnPrepare && fault == nil {
		if e.released == nil {
			e.released = make(map[string]bool)
		}
		e.released[id] = true
	}
	return fault
}

func (e *scriptedInspectionEvidence) AuthorizeInspectionRemoval(_ context.Context, operation *inspectionop.Operation) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	id := operation.Request().TaskID
	e.calls = append(e.calls, "authorize:"+id)
	return e.released[id], e.removalFaults[id]
}

func (e *scriptedInspectionEvidence) recorded() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	calls := slices.Clone(e.calls)
	slices.Sort(calls)
	return calls
}

// nativeOnlyEvidence is the same evidence without the custody extension.
type nativeOnlyEvidence struct{ evidence *scriptedInspectionEvidence }

func (n nativeOnlyEvidence) ValidateLifetime(ctx context.Context, operation *inspectionop.Operation, id string, job queuestatus.Job) error {
	return n.evidence.ValidateLifetime(ctx, operation, id, job)
}

func (n nativeOnlyEvidence) RecoverLifetime(ctx context.Context, operation *inspectionop.Operation) error {
	return n.evidence.RecoverLifetime(ctx, operation)
}

func (n nativeOnlyEvidence) RecordedTerminal(ctx context.Context, operation *inspectionop.Operation) (bool, error) {
	return n.evidence.RecordedTerminal(ctx, operation)
}

// endedInspection writes one ended inspection whose native terminal evidence
// is valid and returns its queue row.
func endedInspection(f supervisorrowfixture.CustodyCleanupFixture, t *testing.T, fill string, id int64, binding inspectioncontract.Binding) queuestatus.Job {
	t.Helper()
	job := f.UnpreparedInspection(t, fill, id, binding)
	// Native preparation retains the legacy worker exit, as maintenance does
	// before it authorizes removal.
	native := NewCleanup(nativeOnlyEvidence{evidence: &scriptedInspectionEvidence{}}, absentWorkspace)
	if err := native.PrepareEndedInspectionEvidence(t.Context(), f.Store, f.Legacy, strings.Repeat(fill, 32), job); err != nil {
		t.Fatal(err)
	}
	return job
}

func absentWorkspace(context.Context, *taskdir.Store, grouprecord.GroupRequestRecord, string, queuestatus.Job, taskdir.ControlReading) (bool, error) {
	return false, nil
}

func authorize(f supervisorrowfixture.CustodyCleanupFixture, t *testing.T, cleanup *Cleanup, jobs []queuestatus.Job) []int64 {
	t.Helper()
	plan, err := cleanup.AuthorizeSuccessfulCleanup(context.Background(), f.Store.Root, f.Supervisor, jobs)
	if err != nil {
		t.Fatal(err)
	}
	removed := slices.Clone(plan.RemoveIDs)
	slices.Sort(removed)
	return removed
}

func TestCleanupCustodyRetainsOnlyUnreleasedInspectionRows(t *testing.T) {
	f := supervisorrowfixture.NewCustodyCleanupFixture(t)
	released := endedInspection(f, t, "a", 7, inspectioncontract.Binding{})
	faulted := endedInspection(f, t, "b", 8, inspectioncontract.Binding{})
	pending := endedInspection(f, t, "c", 9, inspectioncontract.Binding{})
	invalid := endedInspection(f, t, "e", 10, inspectioncontract.Binding{})
	workspaceLabel := (queueprotocol.InspectionIdentity{RootID: f.Store.RootID, TaskID: strings.Repeat("d", 32)}).Label()
	workspaceRow := queuestatus.Job{ID: 11, Label: &workspaceLabel, State: queueprotocol.StateEnded, Group: f.Legacy.Name}
	ordinaryLabel := "delegate:" + f.Store.RootID + ":" + strings.Repeat("f", 32)
	ordinaryRow := queuestatus.Job{ID: 12, Label: &ordinaryLabel, State: queueprotocol.StateEnded, Group: "default"}
	jobs := []queuestatus.Job{released, faulted, pending, invalid, workspaceRow, ordinaryRow}

	evidence := &scriptedInspectionEvidence{
		invalid:       map[string]bool{strings.Repeat("e", 32): true},
		released:      map[string]bool{strings.Repeat("a", 32): true, strings.Repeat("b", 32): true},
		removalFaults: map[string]error{strings.Repeat("b", 32): errors.New("custody pool root is missing")},
	}
	workspaceInspector := func(_ context.Context, _ *taskdir.Store, _ grouprecord.GroupRequestRecord, id string, _ queuestatus.Job, _ taskdir.ControlReading) (bool, error) {
		return id == strings.Repeat("d", 32), nil
	}
	cleanup := NewCleanup(evidence, workspaceInspector)
	if got, want := authorize(f, t, cleanup, jobs), []int64{7, 11}; !slices.Equal(got, want) {
		t.Fatalf("removed rows %v, want only the released inspection and the workspace row %v", got, want)
	}
	wantCalls := []string{"authorize:" + strings.Repeat("a", 32), "authorize:" + strings.Repeat("b", 32), "authorize:" + strings.Repeat("c", 32)}
	if got := evidence.recorded(); !slices.Equal(got, wantCalls) {
		t.Fatalf("custody calls %v, want only validated inspection rows %v", got, wantCalls)
	}

	// Migration's validator never consults custody.
	for _, job := range []queuestatus.Job{faulted, pending} {
		if err := cleanup.InspectEndedJob(context.Background(), f.Store, f.Legacy, job); err != nil {
			t.Fatalf("migration validator of row %d: %v", job.ID, err)
		}
	}
	if got := evidence.recorded(); !slices.Equal(got, wantCalls) {
		t.Fatalf("migration validator consulted custody: %v", got)
	}

	// Without the extension the native policy is unchanged.
	native := NewCleanup(nativeOnlyEvidence{evidence: evidence}, workspaceInspector)
	if got, want := authorize(f, t, native, jobs), []int64{7, 8, 9, 11}; !slices.Equal(got, want) {
		t.Fatalf("native-only cleanup removed %v, want %v", got, want)
	}
}

// Identity-protected preparation keeps its native evidence work and never
// touches custody; the release phase owns that filesystem work.
func TestCleanupPreparationLeavesCustodyToReleasePhase(t *testing.T) {
	f := supervisorrowfixture.NewCustodyCleanupFixture(t)
	managed := f.UnpreparedInspection(t, "a", 7, inspectioncontract.Binding{
		RunnerOwnership: taskmeta.RunnerOwnershipManaged, WorkerExitProof: inspectioncontract.WorkerExitProofGuardianWaitV1,
	})
	legacy := f.UnpreparedInspection(t, "b", 8, inspectioncontract.Binding{})
	evidence := &scriptedInspectionEvidence{}
	cleanup := NewCleanup(evidence, absentWorkspace)
	if err := cleanup.PrepareTerminalEvidence(t.Context(), f.Store.Root, f.Supervisor, []queuestatus.Job{managed, legacy}); err != nil {
		t.Fatal(err)
	}
	if got := evidence.recorded(); len(got) != 0 {
		t.Fatalf("protected preparation called custody: %v", got)
	}
	if !workerObservationRecorded(t, f.Store, strings.Repeat("b", 32)) {
		t.Fatal("protected preparation did not retain the legacy worker exit")
	}
}

// The release phase validates the canonical evidence of each unique ended
// inspection row and releases its custody, joining faults without stopping.
// It runs without queue identity, so it publishes no worker observation.
func TestCleanupReleaseInspectionCustodyPublishesNoObservation(t *testing.T) {
	f := supervisorrowfixture.NewCustodyCleanupFixture(t)
	released := f.UnpreparedInspection(t, "a", 7, inspectioncontract.Binding{})
	faulted := f.UnpreparedInspection(t, "b", 8, inspectioncontract.Binding{})
	invalid := f.UnpreparedInspection(t, "c", 9, inspectioncontract.Binding{})
	duplicate := f.UnpreparedInspection(t, "d", 10, inspectioncontract.Binding{})
	duplicateCopy := duplicate
	duplicateCopy.ID = 11
	workspaceLabel := (queueprotocol.InspectionIdentity{RootID: f.Store.RootID, TaskID: strings.Repeat("e", 32)}).Label()
	workspaceRow := queuestatus.Job{ID: 12, Label: &workspaceLabel, State: queueprotocol.StateEnded, Group: f.Legacy.Name}
	ordinaryLabel := "delegate:" + f.Store.RootID + ":" + strings.Repeat("f", 32)
	ordinaryRow := queuestatus.Job{ID: 13, Label: &ordinaryLabel, State: queueprotocol.StateEnded, Group: "default"}
	custodyFault := errors.New("custody pool root is missing")
	evidence := &scriptedInspectionEvidence{
		invalid:       map[string]bool{strings.Repeat("c", 32): true},
		prepareFaults: map[string]error{strings.Repeat("b", 32): custodyFault},
	}
	cleanup := NewCleanup(evidence, absentWorkspace)
	jobs := []queuestatus.Job{released, faulted, invalid, duplicate, duplicateCopy, workspaceRow, ordinaryRow}
	err := cleanup.ReleaseInspectionCustody(t.Context(), f.Store.Root, f.Supervisor, jobs)
	if !errors.Is(err, custodyFault) || !strings.Contains(err.Error(), strings.Repeat("b", 32)) {
		t.Fatalf("custody release error=%v, want the joined fault naming its inspection", err)
	}
	want := []string{"prepare:" + strings.Repeat("a", 32), "prepare:" + strings.Repeat("b", 32)}
	if got := evidence.recorded(); !slices.Equal(got, want) {
		t.Fatalf("custody calls %v, want only validated unique inspection rows %v", got, want)
	}
	for _, fill := range []string{"a", "b"} {
		if workerObservationRecorded(t, f.Store, strings.Repeat(fill, 32)) {
			t.Fatalf("custody release published a worker observation for inspection %s", fill)
		}
	}
	if err = NewCleanup(nativeOnlyEvidence{evidence: evidence}, absentWorkspace).ReleaseInspectionCustody(t.Context(), f.Store.Root, f.Supervisor, jobs); err != nil {
		t.Fatalf("release without a custody owner: %v", err)
	}
}

// A successful release reaches removal in the same pass; a faulted release
// retains only its own row behind the unchanged removal gate.
func TestCleanupReleasedCustodyReachesRemovalInSamePass(t *testing.T) {
	f := supervisorrowfixture.NewCustodyCleanupFixture(t)
	released := endedInspection(f, t, "a", 7, inspectioncontract.Binding{})
	faulted := endedInspection(f, t, "b", 8, inspectioncontract.Binding{})
	evidence := &scriptedInspectionEvidence{
		releaseOnPrepare: true,
		prepareFaults:    map[string]error{strings.Repeat("b", 32): errors.New("custody pool identity differs")},
	}
	cleanup := NewCleanup(evidence, absentWorkspace)
	jobs := []queuestatus.Job{released, faulted}
	if got := authorize(f, t, cleanup, jobs); len(got) != 0 {
		t.Fatalf("rows %v were removable before custody release", got)
	}
	if err := cleanup.ReleaseInspectionCustody(t.Context(), f.Store.Root, f.Supervisor, jobs); err == nil {
		t.Fatal("custody fault was not reported")
	}
	if got, want := authorize(f, t, cleanup, jobs), []int64{7}; !slices.Equal(got, want) {
		t.Fatalf("removed rows %v after release, want only the released inspection %v", got, want)
	}
}

func workerObservationRecorded(t *testing.T, store *taskdir.Store, id string) bool {
	t.Helper()
	operation, err := inspectionop.LoadOperationContext(t.Context(), store, id)
	if err != nil {
		t.Fatal(err)
	}
	_, _, readErr := operation.ReadWorkerResultContext(t.Context())
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
	return readErr == nil
}
