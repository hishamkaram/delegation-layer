package priorrefusal_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	admissioninspectionid "github.com/hishamkaram/delegation-layer/internal/admission/inspectionid"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementtest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/creationreport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priorrefusal"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/prooffixture"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacecontainer "github.com/hishamkaram/delegation-layer/internal/workspace/resource/container"
)

func inspectionUnavailableCreation() taskcreation.CreationResult {
	return taskcreation.CreationResult{Stage: taskcreation.CreationAdmission, Failure: admissionfailure.WithStage("inspect-provider", admissionfailure.ErrInspectionWorkerUnavailable)}
}

func refusalCandidateRequest() (dispatchrequest.DispatchRequest, taskspec.TaskRecord) {
	predecessor := strings.Repeat("c", 32)
	base := taskspec.TaskRecord{TaskID: strings.Repeat("d", 32), PriorSession: &taskspec.PriorSession{Provider: "fixture", ConversationID: "session", PredecessorTaskID: predecessor}}
	return dispatchrequest.DispatchRequest{ResumeTask: predecessor}, base
}

func TestInspectionRefusalCandidateAdmitsOnlyAPureWorkerRefusal(t *testing.T) {
	request, base := refusalCandidateRequest()
	if !priorrefusal.Candidate(request, base, inspectionUnavailableCreation()) {
		t.Fatal("pure inspection worker refusal of a prospective continuation was not a candidate")
	}
	interactive := base
	interactive.RequestedConfig.Interactive = true
	if !priorrefusal.Candidate(request, interactive, inspectionUnavailableCreation()) {
		t.Fatal("pure inspection worker refusal of an interactive continuation was not a candidate")
	}
	otherPredecessor := request
	otherPredecessor.ResumeTask = strings.Repeat("e", 32)
	created := inspectionUnavailableCreation()
	created.TaskRecord = taskcreation.CreationRecordCreated
	submitted := inspectionUnavailableCreation()
	submitted.Submission = &submissionresult.SubmissionResult{}
	joined := inspectionUnavailableCreation()
	joined.Failure = errors.Join(joined.Failure, task.ErrEvidenceFault)
	expired := taskcreation.CreationResult{Stage: taskcreation.CreationAdmission, Failure: admissionfailure.WithStage("inspect-provider", inspectioncontract.ErrAdmissionExpired)}
	otherStage := taskcreation.CreationResult{Stage: taskcreation.CreationAdmission, Failure: admissionfailure.WithStage("prepare-admission", admissionfailure.ErrInspectionWorkerUnavailable)}
	profile := inspectionUnavailableCreation()
	profile.Stage = taskcreation.CreationProfile
	fresh := dispatchrequest.DispatchRequest{}
	for name, tc := range map[string]struct {
		request dispatchrequest.DispatchRequest
		base    taskspec.TaskRecord
		created taskcreation.CreationResult
	}{
		"fresh dispatch":                {fresh, taskspec.TaskRecord{TaskID: base.TaskID}, inspectionUnavailableCreation()},
		"another predecessor":           {otherPredecessor, base, inspectionUnavailableCreation()},
		"created record":                {request, base, created},
		"submitted task":                {request, base, submitted},
		"joined independent fault":      {request, base, joined},
		"admission deadline expired":    {request, base, expired},
		"other admission stage":         {request, base, otherStage},
		"failure after admission stage": {request, base, profile},
		"no failure":                    {request, base, taskcreation.CreationResult{Stage: taskcreation.CreationAdmission}},
	} {
		if priorrefusal.Candidate(tc.request, tc.base, tc.created) {
			t.Errorf("%s was a predecessor refusal candidate", name)
		}
	}
}

// refusalFixture is a store holding a predecessor and its prospective
// successor's inspection journal, completed as the worker leaves it.
type refusalFixture struct {
	store       *taskdir.Store
	predecessor *taskspec.TaskRecord
	successor   taskspec.TaskRecord
}

func newRefusalFixture(t *testing.T) refusalFixture {
	t.Helper()
	store, td, predecessor := lifecyclefixture.NewAppTestTask(t, false)
	retirementtest.CloseLifetime(t, td, lifetimerecord.LifetimeTerminationBudget)
	successor := *predecessor
	successor.TaskID = strings.Repeat("d", 32)
	successor.PriorSession = &taskspec.PriorSession{Provider: predecessor.Provider, ConversationID: "session", PredecessorTaskID: predecessor.TaskID}
	return refusalFixture{store: store, predecessor: predecessor, successor: successor}
}

// completeInspection completes the successor's journal as unavailable, with
// the worker's predecessor refusal when refused is true.
func (f refusalFixture) completeInspection(t *testing.T, refused bool) {
	t.Helper()
	digest := strings.Repeat("a", 64)
	open := func(request taskspec.TaskRecord, binding inspectioncontract.Binding, now time.Time) (*inspectionop.Operation, error) {
		return inspectionop.OpenOperation(f.store, request, binding, now)
	}
	if f.successor.Workspace != nil {
		id, idErr := admissioninspectionid.OperationID(t.Context(), f.store, f.successor)
		if idErr != nil {
			t.Fatal(idErr)
		}
		open = func(request taskspec.TaskRecord, binding inspectioncontract.Binding, now time.Time) (*inspectionop.Operation, error) {
			return inspectionop.OpenOperationWithIdentityContext(t.Context(), f.store, request, binding, id, now)
		}
	}
	operation, err := open(f.successor, inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1", DefinitionSHA256: digest,
		HelperExecutable: "/usr/local/bin/inspection-helper", HelperSHA256: digest,
		WorkerExecutable: "/usr/local/bin/inspection-worker", WorkerSHA256: digest,
		Supervisor: supervisorref.SupervisorRef{
			ClientExecutable: "/usr/local/bin/pueue", ClientSHA256: digest, ResolvedConfigSHA256: digest,
			Endpoint: "/private/pueue.sock", ConfigPath: "/private/pueue.yml", ConfigDigest: digest, ObservedVersion: pueuefixture.FixtureVersion,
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
		err = operation.Complete(inspectioncontract.ResultUnavailable, nil, time.Now().UTC())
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
		pruned, observationErr := priorrefusal.Pruned(t.Context(), fixture.store, fixture.successor)
		if observationErr != nil || pruned == nil || !prooferr.AllErrorCauses(pruned, func(cause error) bool { return errors.Is(cause, taskretirement.ErrTaskPruned) }) {
			t.Fatalf("refused retired predecessor = %v, %v; want pure ErrTaskPruned", pruned, observationErr)
		}
	})
	t.Run("native failure then retirement", func(t *testing.T) {
		fixture := newRefusalFixture(t)
		fixture.completeInspection(t, false)
		fixture.retire(t)
		pruned, observationErr := priorrefusal.Pruned(t.Context(), fixture.store, fixture.successor)
		if pruned != nil || observationErr != nil {
			t.Fatalf("ordinary failure then retirement = %v, %v; want original failure", pruned, observationErr)
		}
	})
	t.Run("predecessor present", func(t *testing.T) {
		fixture := newRefusalFixture(t)
		fixture.completeInspection(t, true)
		pruned, observationErr := priorrefusal.Pruned(t.Context(), fixture.store, fixture.successor)
		if pruned != nil || observationErr != nil {
			t.Fatalf("refusal with present predecessor = %v, %v; want original failure", pruned, observationErr)
		}
	})
	t.Run("unreadable retirement record", func(t *testing.T) {
		fixture := newRefusalFixture(t)
		fixture.retire(t)
		fixture.completeInspection(t, true)
		retirementtest.CorruptRecord(t, fixture.store, fixture.predecessor.TaskID)
		pruned, observationErr := priorrefusal.Pruned(t.Context(), fixture.store, fixture.successor)
		if pruned != nil || observationErr == nil {
			t.Fatalf("corrupt retirement record = %v, %v; want an observation fault", pruned, observationErr)
		}
	})
	t.Run("no inspection journal", func(t *testing.T) {
		fixture := newRefusalFixture(t)
		fixture.retire(t)
		pruned, observationErr := priorrefusal.Pruned(t.Context(), fixture.store, fixture.successor)
		if pruned != nil || observationErr != nil {
			t.Fatalf("absent journal = %v, %v; want original failure", pruned, observationErr)
		}
	})
}

// Attributing an already failed creation to a retired predecessor only names
// the failure the dispatch reports, so it reads the inspection journal and
// the retirement record as a report: it issues no proof and cannot fail on
// one.
func TestInspectionPredecessorPrunedIsReportedWithoutAProof(t *testing.T) {
	fixture := newRefusalFixture(t)
	fixture.retire(t)
	fixture.completeInspection(t, true)
	fault := &prooffixture.EveryDirectoryProofFault{}
	fixture.store.SetFaultInjector(fault)
	t.Cleanup(func() { fixture.store.SetFaultInjector(nil) })
	pruned, observationErr := priorrefusal.Pruned(t.Context(), fixture.store, fixture.successor)
	if observationErr != nil || pruned == nil || !prooferr.AllErrorCauses(pruned, func(cause error) bool { return errors.Is(cause, taskretirement.ErrTaskPruned) }) || fault.Proofs() != 0 {
		t.Fatalf("reported refusal = %v, %v with %d proofs; want pure ErrTaskPruned and no proof", pruned, observationErr, fault.Proofs())
	}
}

// A managed continuation resolves its inspection journal through the
// workspace reservation. That identity is part of the same report: the
// resource and its reservation are read without a proof, so the refusal is
// attributed with no barrier and no uncertainty joined to the failure.
func TestManagedInspectionPredecessorPrunedResolvesItsIdentityWithoutAProof(t *testing.T) {
	fixture := newRefusalFixture(t)
	digest := taskdigest.ComputeSHA256([]byte("managed continuation intent"))
	resource, err := workspaceresource.EstablishResource(t.Context(), fixture.store, registrationcontract.ResourceRequest{
		SchemaVersion: task.SchemaVersion, RootID: fixture.store.RootID, WorkspaceID: strings.Repeat("e", 32), TaskID: fixture.successor.TaskID,
		RequestSHA256: digest, SourceCwd: fixture.successor.CanonicalCwd, Container: workspacecontainer.Path(fixture.store.Root, fixture.store.RootID), BudgetNanos: int64(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	reservation, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: fixture.successor.TaskID, SHA256: digest})
	if closeErr := resource.Close(); err != nil || closeErr != nil {
		t.Fatal(errors.Join(err, closeErr))
	}
	fixture.successor.Workspace = &taskworkspace.WorkspaceBinding{ID: resource.Request().WorkspaceID, Reservation: reservation.Sequence, RequestSHA256: digest, BudgetNanos: int64(time.Minute)}
	fixture.retire(t)
	fixture.completeInspection(t, true)
	fault := &prooffixture.EveryDirectoryProofFault{}
	fixture.store.SetFaultInjector(fault)
	t.Cleanup(func() { fixture.store.SetFaultInjector(nil) })
	pruned, observationErr := priorrefusal.Pruned(t.Context(), fixture.store, fixture.successor)
	if observationErr != nil || pruned == nil || !prooferr.AllErrorCauses(pruned, func(cause error) bool { return errors.Is(cause, taskretirement.ErrTaskPruned) }) || fault.Proofs() != 0 {
		t.Fatalf("managed reported refusal = %v, %v with %d proofs; want pure ErrTaskPruned and no proof", pruned, observationErr, fault.Proofs())
	}
}

// TestProjectCreationReportsOnlyProvenInspectionRefusal drives the dispatch
// owner that turns an admission creation outcome into the public result. A
// durable worker refusal of a retired predecessor becomes the predecessor
// failure with no creation; an ordinary inspection failure keeps its creation;
// an unreadable retirement record keeps it with the observation fault joined.
func TestProjectCreationReportsOnlyProvenInspectionRefusal(t *testing.T) {
	workerUnavailableOnly := func(err error) bool {
		return prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, admissionfailure.ErrInspectionWorkerUnavailable) })
	}
	project := func(t *testing.T, fixture refusalFixture) dispatchresult.DispatchResult {
		t.Helper()
		request := dispatchrequest.DispatchRequest{ResumeTask: fixture.predecessor.TaskID}
		return creationreport.Project(t.Context(), request, dispatchscope.DispatchOptions{}, fixture.store, fixture.successor, inspectionUnavailableCreation(), nil, dispatchresult.DispatchResult{TaskID: fixture.successor.TaskID, Record: dispatchresult.RecordAbsent})
	}
	t.Run("worker refusal of retired predecessor", func(t *testing.T) {
		fixture := newRefusalFixture(t)
		fixture.retire(t)
		fixture.completeInspection(t, true)
		result := project(t, fixture)
		var staged *admissionfailure.StageError
		if result.Creation != nil || result.Phase != dispatchresult.DispatchPredecessor || !errors.As(result.Failure, &staged) || staged.Stage() != "resolve-predecessor" ||
			!prooferr.AllErrorCauses(result.Failure, func(cause error) bool { return errors.Is(cause, taskretirement.ErrTaskPruned) }) {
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
		if result.Creation == nil || result.Failure != nil || !errors.Is(result.Creation.Err(), admissionfailure.ErrInspectionWorkerUnavailable) || workerUnavailableOnly(result.Creation.Err()) {
			t.Fatalf("corrupt retirement record projected %+v (%v), want original creation with the observation fault joined", result, result.Creation)
		}
	})
}
