package tasklifecycle

import (
	"errors"
	"strings"
	"testing"
	"time"

	admissioncore "github.com/hishamkaram/delegation-layer/internal/admission"
	"github.com/hishamkaram/delegation-layer/internal/inspection"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/retirementtest"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func inspectionUnavailableCreation() CreationResult {
	return CreationResult{Stage: CreationAdmission, Failure: admissioncore.WithStage("inspect-provider", admissioncore.ErrInspectionWorkerUnavailable)}
}

func refusalCandidateRequest() (DispatchRequest, task.TaskRecord) {
	predecessor := strings.Repeat("c", 32)
	base := task.TaskRecord{TaskID: strings.Repeat("d", 32), PriorSession: &task.PriorSession{Provider: "fixture", ConversationID: "session", PredecessorTaskID: predecessor}}
	return DispatchRequest{ResumeTask: predecessor}, base
}

func TestInspectionRefusalCandidateAdmitsOnlyAPureWorkerRefusal(t *testing.T) {
	request, base := refusalCandidateRequest()
	if !inspectionRefusalCandidate(request, base, inspectionUnavailableCreation()) {
		t.Fatal("pure inspection worker refusal of a prospective continuation was not a candidate")
	}
	interactive := base
	interactive.RequestedConfig.Interactive = true
	otherPredecessor := request
	otherPredecessor.ResumeTask = strings.Repeat("e", 32)
	created := inspectionUnavailableCreation()
	created.TaskRecord = CreationRecordCreated
	submitted := inspectionUnavailableCreation()
	submitted.Submission = &SubmissionResult{}
	joined := inspectionUnavailableCreation()
	joined.Failure = errors.Join(joined.Failure, task.ErrEvidenceFault)
	expired := CreationResult{Stage: CreationAdmission, Failure: admissioncore.WithStage("inspect-provider", inspection.ErrAdmissionExpired)}
	otherStage := CreationResult{Stage: CreationAdmission, Failure: admissioncore.WithStage("prepare-admission", admissioncore.ErrInspectionWorkerUnavailable)}
	profile := inspectionUnavailableCreation()
	profile.Stage = CreationProfile
	fresh := DispatchRequest{}
	for name, tc := range map[string]struct {
		request DispatchRequest
		base    task.TaskRecord
		created CreationResult
	}{
		"fresh dispatch":                {fresh, task.TaskRecord{TaskID: base.TaskID}, inspectionUnavailableCreation()},
		"interactive continuation":      {request, interactive, inspectionUnavailableCreation()},
		"another predecessor":           {otherPredecessor, base, inspectionUnavailableCreation()},
		"created record":                {request, base, created},
		"submitted task":                {request, base, submitted},
		"joined independent fault":      {request, base, joined},
		"admission deadline expired":    {request, base, expired},
		"other admission stage":         {request, base, otherStage},
		"failure after admission stage": {request, base, profile},
		"no failure":                    {request, base, CreationResult{Stage: CreationAdmission}},
	} {
		if inspectionRefusalCandidate(tc.request, tc.base, tc.created) {
			t.Errorf("%s was a predecessor refusal candidate", name)
		}
	}
}

// refusalFixture is a store holding a predecessor and its prospective
// successor's inspection journal, completed as the worker leaves it.
type refusalFixture struct {
	store       *taskdir.Store
	predecessor *task.TaskRecord
	successor   task.TaskRecord
}

func newRefusalFixture(t *testing.T) refusalFixture {
	t.Helper()
	store, td, predecessor := lifecyclefixture.NewAppTestTask(t, false)
	retirementtest.CloseLifetime(t, td, task.LifetimeTerminationBudget)
	successor := *predecessor
	successor.TaskID = strings.Repeat("d", 32)
	successor.PriorSession = &task.PriorSession{Provider: predecessor.Provider, ConversationID: "session", PredecessorTaskID: predecessor.TaskID}
	return refusalFixture{store: store, predecessor: predecessor, successor: successor}
}

// completeInspection completes the successor's journal as unavailable, with
// the worker's predecessor refusal when refused is true.
func (f refusalFixture) completeInspection(t *testing.T, refused bool) {
	t.Helper()
	digest := strings.Repeat("a", 64)
	operation, err := inspection.OpenOperation(f.store, f.successor, inspection.Binding{
		DefinitionRevision: "inspection-v1", DefinitionSHA256: digest,
		HelperExecutable: "/usr/local/bin/inspection-helper", HelperSHA256: digest,
		WorkerExecutable: "/usr/local/bin/inspection-worker", WorkerSHA256: digest,
		Supervisor: task.SupervisorRef{
			ClientExecutable: "/usr/local/bin/pueue", ClientSHA256: digest, ResolvedConfigSHA256: digest,
			Endpoint: "/private/pueue.sock", ConfigPath: "/private/pueue.yml", ConfigDigest: digest, ObservedVersion: pueue.FixtureVersion,
		},
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	permit, err := operation.ClaimStart(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if refused {
		err = operation.CompletePredecessorRefusalContext(t.Context(), time.Now().UTC())
	} else {
		err = operation.Complete(inspection.ResultUnavailable, nil, time.Now().UTC())
	}
	if err != nil {
		t.Fatal(err)
	}
}

func (f refusalFixture) retire(t *testing.T) {
	t.Helper()
	retirementtest.EnableRetention(t, f.store)
	retirementtest.RetireClosed(t, f.store, f.predecessor.TaskID)
}

// TestInspectionPredecessorPrunedRequiresWorkerRefusalAndRetirement proves
// the caller attributes predecessor_pruned only when the worker durably
// observed the retirement and the store still proves it. A native failure
// followed by retirement, a present predecessor, or an unreadable retirement
// record keep the original inspection failure.
func TestInspectionPredecessorPrunedRequiresWorkerRefusalAndRetirement(t *testing.T) {
	t.Run("worker refusal and retirement", func(t *testing.T) {
		fixture := newRefusalFixture(t)
		fixture.retire(t)
		fixture.completeInspection(t, true)
		pruned, observationErr := inspectionPredecessorPruned(t.Context(), fixture.store, fixture.successor)
		if observationErr != nil || pruned == nil || !task.AllErrorCauses(pruned, func(cause error) bool { return errors.Is(cause, task.ErrTaskPruned) }) {
			t.Fatalf("refused retired predecessor = %v, %v; want pure ErrTaskPruned", pruned, observationErr)
		}
	})
	t.Run("native failure then retirement", func(t *testing.T) {
		fixture := newRefusalFixture(t)
		fixture.completeInspection(t, false)
		fixture.retire(t)
		pruned, observationErr := inspectionPredecessorPruned(t.Context(), fixture.store, fixture.successor)
		if pruned != nil || observationErr != nil {
			t.Fatalf("ordinary failure then retirement = %v, %v; want original failure", pruned, observationErr)
		}
	})
	t.Run("predecessor present", func(t *testing.T) {
		fixture := newRefusalFixture(t)
		fixture.completeInspection(t, true)
		pruned, observationErr := inspectionPredecessorPruned(t.Context(), fixture.store, fixture.successor)
		if pruned != nil || observationErr != nil {
			t.Fatalf("refusal with present predecessor = %v, %v; want original failure", pruned, observationErr)
		}
	})
	t.Run("unreadable retirement record", func(t *testing.T) {
		fixture := newRefusalFixture(t)
		fixture.retire(t)
		fixture.completeInspection(t, true)
		retirementtest.CorruptRecord(t, fixture.store, fixture.predecessor.TaskID)
		pruned, observationErr := inspectionPredecessorPruned(t.Context(), fixture.store, fixture.successor)
		if pruned != nil || observationErr == nil {
			t.Fatalf("corrupt retirement record = %v, %v; want an observation fault", pruned, observationErr)
		}
	})
	t.Run("no inspection journal", func(t *testing.T) {
		fixture := newRefusalFixture(t)
		fixture.retire(t)
		pruned, observationErr := inspectionPredecessorPruned(t.Context(), fixture.store, fixture.successor)
		if pruned != nil || observationErr != nil {
			t.Fatalf("absent journal = %v, %v; want original failure", pruned, observationErr)
		}
	})
}

// TestProjectCreationReportsOnlyProvenInspectionRefusal drives the dispatch
// owner that turns an admission creation outcome into the public result. A
// durable worker refusal of a retired predecessor becomes the predecessor
// failure with no creation; an ordinary inspection failure keeps its creation;
// an unreadable retirement record keeps it with the observation fault joined.
func TestProjectCreationReportsOnlyProvenInspectionRefusal(t *testing.T) {
	workerUnavailableOnly := func(err error) bool {
		return task.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, admissioncore.ErrInspectionWorkerUnavailable) })
	}
	project := func(t *testing.T, fixture refusalFixture) DispatchResult {
		t.Helper()
		request := DispatchRequest{ResumeTask: fixture.predecessor.TaskID}
		return projectCreationContext(t.Context(), request, DispatchOptions{}, fixture.store, fixture.successor, inspectionUnavailableCreation(), nil, DispatchResult{TaskID: fixture.successor.TaskID, Record: RecordAbsent})
	}
	t.Run("worker refusal of retired predecessor", func(t *testing.T) {
		fixture := newRefusalFixture(t)
		fixture.retire(t)
		fixture.completeInspection(t, true)
		result := project(t, fixture)
		var staged *admissioncore.StageError
		if result.Creation != nil || result.Phase != DispatchPredecessor || !errors.As(result.Failure, &staged) || staged.Stage() != "resolve-predecessor" ||
			!task.AllErrorCauses(result.Failure, func(cause error) bool { return errors.Is(cause, task.ErrTaskPruned) }) {
			t.Fatalf("refused retired predecessor projected %+v (%v), want resolve-predecessor pure ErrTaskPruned without creation", result, result.Failure)
		}
	})
	t.Run("ordinary unavailable inspection", func(t *testing.T) {
		fixture := newRefusalFixture(t)
		fixture.completeInspection(t, false)
		fixture.retire(t)
		result := project(t, fixture)
		if result.Creation == nil || result.Failure != nil || !workerUnavailableOnly(result.Creation.Err()) {
			t.Fatalf("ordinary inspection failure projected %+v, want the original creation", result)
		}
	})
	t.Run("unreadable retirement record", func(t *testing.T) {
		fixture := newRefusalFixture(t)
		fixture.retire(t)
		fixture.completeInspection(t, true)
		retirementtest.CorruptRecord(t, fixture.store, fixture.predecessor.TaskID)
		result := project(t, fixture)
		if result.Creation == nil || result.Failure != nil || !errors.Is(result.Creation.Err(), admissioncore.ErrInspectionWorkerUnavailable) || workerUnavailableOnly(result.Creation.Err()) {
			t.Fatalf("corrupt retirement record projected %+v (%v), want original creation with the observation fault joined", result, result.Creation)
		}
	})
}
