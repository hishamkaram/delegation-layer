package inspectionreplay

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// TestAdmissionReusesCompletedRuntimeProofAcrossProviderUpdate replaces the
// retired provider identity drift rejection. A completed capability proof is
// historical evidence: a provider-only change keeps the same journal unchanged
// and never reruns it, while a changed worker identity is still refused.
func TestAdmissionReusesCompletedRuntimeProofAcrossProviderUpdate(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	supervisor, _ := supervisorfixtureinspection.NewBlockingSupervisor(t, store.RootID)
	oldBinding := inspectioncontract.Binding{
		DefinitionRevision: providercontract.RuntimeInspectionRevision,
		DefinitionSHA256:   strings.Repeat("a", 64),
		CapabilitySHA256:   strings.Repeat("b", 64),
		HelperExecutable:   "/usr/bin/true",
		HelperSHA256:       strings.Repeat("c", 64),
		WorkerExecutable:   "/usr/bin/true",
		WorkerSHA256:       strings.Repeat("d", 64),
		Environment:        []string{"LANG=C"},
		Supervisor:         supervisor.Binding(),
	}
	proof := completeRuntimeOperation(t, store, request, oldBinding)
	currentBinding := oldBinding
	currentBinding.DefinitionSHA256 = strings.Repeat("e", 64)
	currentBinding.HelperExecutable = "/opt/provider/next/provider"
	currentBinding.HelperSHA256 = ""
	replayed, err := OpenInspectionOperationContext(t.Context(), store, request, currentBinding, time.Now().UTC())
	if err != nil {
		t.Fatalf("completed proof was refused after a provider-only change: %v", err)
	}
	replayedProof, err := replayed.ReadProofContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(replayed.Request().Binding, oldBinding) || string(replayedProof) != string(proof) {
		t.Fatalf("completed proof was rewritten: binding=%+v", replayed.Request().Binding)
	}
	if err = replayed.Close(); err != nil {
		t.Fatal(err)
	}
	workerChanged := currentBinding
	workerChanged.WorkerSHA256 = strings.Repeat("f", 64)
	refused, err := OpenInspectionOperationContext(t.Context(), store, request, workerChanged, time.Now().UTC())
	if refused != nil || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("completed proof crossed a worker identity change: operation=%v err=%v", refused, err)
	}
}

// completeRuntimeOperation records one completed admission inspection for
// binding and returns its sealed proof.
func completeRuntimeOperation(t *testing.T, store *taskdir.Store, request taskspec.TaskRecord, binding inspectioncontract.Binding) json.RawMessage {
	t.Helper()
	openedAt := time.Now().UTC()
	operation, err := inspectionop.OpenOperation(store, request, binding, openedAt)
	if err != nil {
		t.Fatal(err)
	}
	submission, err := operation.ClaimSubmissionContext(context.Background(), openedAt.Add(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err = submission.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	start, err := operation.ClaimStart(openedAt.Add(2 * time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = operation.Complete(inspectioncontract.ResultEligible, []byte(`{"eligible":true}`), openedAt.Add(3*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceipt(17); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordWorkerSuccess(17); err != nil {
		t.Fatal(err)
	}
	proof, err := operation.ReadProofContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
	return proof
}

func TestAdmissionReplayReprobesIncompleteMarkerlessRuntimeAfterRefresh(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	supervisor, _ := supervisorfixtureinspection.NewBlockingSupervisor(t, store.RootID)
	oldBinding := inspectioncontract.Binding{
		DefinitionRevision: providercontract.RuntimeInspectionRevision,
		DefinitionSHA256:   strings.Repeat("a", 64),
		HelperExecutable:   "/usr/bin/provider-old",
		HelperSHA256:       strings.Repeat("b", 64),
		WorkerExecutable:   "/usr/bin/true",
		WorkerSHA256:       strings.Repeat("c", 64),
		Environment:        []string{"LANG=C"},
		Supervisor:         supervisor.Binding(),
	}
	operation, err := inspectionop.OpenOperation(store, request, oldBinding, time.Unix(100, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	currentBinding := oldBinding
	currentBinding.DefinitionSHA256 = strings.Repeat("d", 64)
	currentBinding.CapabilitySHA256 = strings.Repeat("e", 64)
	currentBinding.HelperExecutable = "/usr/bin/provider-new"
	currentBinding.HelperSHA256 = strings.Repeat("f", 64)
	currentBinding.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	currentBinding.EnvironmentRecorded = true
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	allowed, replayErr := allowIncompleteMarkerlessRuntimeReplay(canceled, operation, oldBinding, currentBinding)
	if allowed || !errors.Is(replayErr, context.Canceled) {
		t.Fatalf("markerless replay discarded caller cancellation: allowed=%v err=%v", allowed, replayErr)
	}
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
	replayed, err := OpenInspectionOperationContext(t.Context(), store, request, currentBinding, time.Unix(101, 0).UTC())
	if err != nil {
		t.Fatalf("incomplete markerless runtime journal was not reopened for re-probe: %v", err)
	}
	defer func() {
		if closeErr := replayed.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if got := replayed.Request().Binding; !reflect.DeepEqual(got, oldBinding) {
		t.Fatalf("replay mutated immutable markerless binding: got=%+v want=%+v", got, oldBinding)
	}
}
