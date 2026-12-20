package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionresult"
	workerproof "github.com/hishamkaram/delegation-layer/internal/app/inspectionworker/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workerstart"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestRunInspectionWorkerRejectsInvalidTaskBeforeOpeningState(t *testing.T) {
	called := false
	got := runInspectionWorkerMode(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "missing"), "invalid", false, Dependencies{
		PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
			called = true
			return providercandidate.ProfileCandidate{}, nil
		},
	})
	if !errors.Is(got, admissionfailure.ErrInspectionWorkerUnavailable) {
		t.Fatalf("error=%v, want fixed worker error", got)
	}
	if called {
		t.Fatal("candidate preparation ran for an invalid task ID")
	}
}

func TestRunInspectionWorkerNeverCreatesMissingStore(t *testing.T) {
	root := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "missing-state")
	got := runInspectionWorkerMode(root, strings.Repeat("a", 32), false, Dependencies{})
	if !errors.Is(got, admissionfailure.ErrInspectionWorkerUnavailable) {
		t.Fatalf("error=%v, want fixed worker error", got)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("worker created or changed missing store %q: %v", root, err)
	}
}

// nthProofFault fails only the nth directory proof.
type nthProofFault struct {
	faultfixture.BaseFaultInjector
	failAt int
	calls  int
}

func (f *nthProofFault) OnDirBarrier(string) error {
	f.calls++
	if f.calls == f.failAt {
		return errors.New("injected worker proof failure")
	}
	return nil
}

// managedInspectionWorkerRun runs the managed fixture's worker; its native
// inspection stops right after the start.
func managedInspectionWorkerRun(t *testing.T, fixture *workerstart.Fixture, nativeStarts *atomic.Int32) func() error {
	t.Helper()
	if err := fixture.Operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	deps := Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Environment:     os.Environ(),
		PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
			nativeStarts.Add(1)
			return providercandidate.ProfileCandidate{}, errors.New("fixture stops after start")
		},
		SupervisorOptions: pueue.Options{Environment: fixture.SupervisorEnvironment, ObservationTimeout: time.Second},
	}
	return func() error {
		return runInspectionWorkerOperationModeWithLifetime(fixture.Store.Root, fixture.Operation.Request().TaskID, true, nil, deps, fixture.Store)
	}
}

// The worker keeps a failed receipt proof classified at its resume-supervisor
// stage, claims no start, and starts on a retry once the proof succeeds.
func TestManagedInspectionWorkerKeepsUnprovenReceiptAtResumeStage(t *testing.T) {
	fixture := workerstart.New(t, metarecord.RunnerOwnershipManaged)
	var nativeStarts atomic.Int32
	run := managedInspectionWorkerRun(t, fixture, &nativeStarts)
	// Each earlier proof fails its own stage; the first one that reaches the
	// resume stage is the receipt's.
	var err error
	for failAt := 1; inspectionresult.Stage(err, "") != "resume-supervisor"; failAt++ {
		fault := &nthProofFault{failAt: failAt}
		fixture.Store.SetFaultInjector(fault)
		err = run()
		fixture.Store.SetFaultInjector(nil)
		if fault.calls < failAt || nativeStarts.Load() != 0 {
			t.Fatalf("no proof before the start failed the resume stage: native_starts=%d err=%v", nativeStarts.Load(), err)
		}
	}
	workerproof.RequireUnprovenStage(t, err, "resume-supervisor")
	workerstart.RequireUnclaimed(t, fixture.Store, fixture.Operation.Request().TaskID)

	err = run()
	if stage := inspectionresult.Stage(err, ""); stage == "resume-supervisor" || stage == "claim-start" || nativeStarts.Load() != 1 {
		t.Fatalf("proven receipt did not start the worker: stage=%q native_starts=%d err=%v", stage, nativeStarts.Load(), err)
	}
}

// startClaimProofFault fails the post-link proof of the start claim.
type startClaimProofFault struct {
	faultfixture.BaseFaultInjector
	calls int
}

func (f *startClaimProofFault) OnPostLinkDirBarrier(destination string) error {
	if filepath.Base(destination) != "start.json" {
		return nil
	}
	f.calls++
	return errors.New("injected start claim proof failure")
}

// An unproven start claim keeps its class at the claim-start stage and
// starts nothing. The linked claim stays consumed by design, so no retry
// starts this operation.
func TestManagedInspectionWorkerKeepsUnprovenClaimAtClaimStage(t *testing.T) {
	fixture := workerstart.New(t, metarecord.RunnerOwnershipManaged)
	var nativeStarts atomic.Int32
	run := managedInspectionWorkerRun(t, fixture, &nativeStarts)
	fault := &startClaimProofFault{}
	fixture.Store.SetFaultInjector(fault)
	err := run()
	fixture.Store.SetFaultInjector(nil)
	workerproof.RequireUnprovenStage(t, err, "claim-start")
	if fault.calls != 1 || nativeStarts.Load() != 0 {
		t.Fatalf("unproven start claim: proofs=%d native_starts=%d", fault.calls, nativeStarts.Load())
	}
}

// A failed proof while loading the operation keeps its class at the
// load-operation stage and starts nothing; the retry loads and starts.
func TestManagedInspectionWorkerKeepsUnprovenLoadAtLoadStage(t *testing.T) {
	fixture := workerstart.New(t, metarecord.RunnerOwnershipManaged)
	var nativeStarts atomic.Int32
	run := managedInspectionWorkerRun(t, fixture, &nativeStarts)
	fault := &nthProofFault{failAt: 1}
	fixture.Store.SetFaultInjector(fault)
	err := run()
	fixture.Store.SetFaultInjector(nil)
	workerproof.RequireUnprovenStage(t, err, "load-operation")
	if nativeStarts.Load() != 0 {
		t.Fatalf("unproven operation load started %d inspections", nativeStarts.Load())
	}
	workerstart.RequireUnclaimed(t, fixture.Store, fixture.Operation.Request().TaskID)

	err = run()
	if stage := inspectionresult.Stage(err, ""); stage == "load-operation" || nativeStarts.Load() != 1 {
		t.Fatalf("proven operation did not start the worker: stage=%q native_starts=%d err=%v", stage, nativeStarts.Load(), err)
	}
}

// completionProofFault fails the post-link proof of completion.json and,
// from then on, every directory proof, so the operation's own completion
// repair cannot prove the linked record either.
type completionProofFault struct {
	faultfixture.BaseFaultInjector
	calls int
}

func (f *completionProofFault) OnPostLinkDirBarrier(destination string) error {
	if filepath.Base(destination) != "completion.json" {
		return nil
	}
	f.calls++
	return errors.New("injected completion proof failure")
}

func (f *completionProofFault) OnDirBarrier(string) error {
	if f.calls == 0 {
		return nil
	}
	return errors.New("injected completion repair proof failure")
}

// A worker whose failure completion cannot be proven reports that completion
// stage as uncertain durability rather than an ordinary worker failure; once
// the proof succeeds the same completion is sealed and the original stage is
// reported.
func TestManagedInspectionWorkerKeepsUnprovenCompletionAtCompleteStage(t *testing.T) {
	fixture := workerstart.New(t, metarecord.RunnerOwnershipManaged)
	var nativeStarts atomic.Int32
	run := managedInspectionWorkerRun(t, fixture, &nativeStarts)
	fault := &completionProofFault{}
	fixture.Store.SetFaultInjector(fault)
	err := run()
	fixture.Store.SetFaultInjector(nil)
	workerproof.RequireUnprovenStage(t, err, "complete-failure")
	if fault.calls == 0 || nativeStarts.Load() != 1 {
		t.Fatalf("completion fixture: proofs=%d native_starts=%d", fault.calls, nativeStarts.Load())
	}

	ctx, cancel := context.WithDeadline(t.Context(), fixture.Operation.Deadline())
	defer cancel()
	err = inspectionresult.CompleteFailure(ctx, fixture.Operation, "prepare-candidate", func(error) {})
	if inspectionresult.Stage(err, "") != "prepare-candidate" || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven completion retry = %v, want the sealed prepare-candidate failure", err)
	}
}

// A failed proof inside a callback stage is not an unavailable result: the
// worker publishes no completion and returns the stage with its class. The
// cause here is a real proof-bearing journal read made by the candidate
// preparation while every directory proof fails. Once proofs succeed, the
// same read answers and the operation can still be completed.
func TestManagedInspectionWorkerPublishesNoCompletionForUnprovenCallback(t *testing.T) {
	fixture := workerstart.New(t, metarecord.RunnerOwnershipManaged)
	if err := fixture.Operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	taskID := fixture.Operation.Request().TaskID
	fault := &workerproof.FailingProofs{}
	var prepared atomic.Int32
	deps := Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Environment:     os.Environ(),
		PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
			prepared.Add(1)
			fixture.Store.SetFaultInjector(fault)
			defer fixture.Store.SetFaultInjector(nil)
			_, err := fixture.Operation.ReceiptContext(t.Context())
			return providercandidate.ProfileCandidate{}, err
		},
		SupervisorOptions: pueue.Options{Environment: fixture.SupervisorEnvironment, ObservationTimeout: time.Second},
	}
	err := runInspectionWorkerOperationModeWithLifetime(fixture.Store.Root, taskID, true, nil, deps, fixture.Store)
	workerproof.RequireUnprovenStage(t, err, "prepare-candidate")
	if prepared.Load() != 1 || fault.Calls == 0 {
		t.Fatalf("callback fixture: prepared=%d proofs=%d", prepared.Load(), fault.Calls)
	}
	workerproof.RequireNoCompletion(t, fixture.Store, taskID)

	if _, err = fixture.Operation.ReceiptContext(t.Context()); err != nil {
		t.Fatalf("receipt read after the proof: %v", err)
	}
	ctx, cancel := context.WithDeadline(t.Context(), fixture.Operation.Deadline())
	defer cancel()
	if err = inspectionresult.CompleteFailure(ctx, fixture.Operation, "prepare-candidate", func(error) {}); inspectionresult.Stage(err, "") != "prepare-candidate" || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("completion after the proof = %v", err)
	}
}

func TestSupervisedInspectionMarkerReconcilesNonManagedBindings(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ownership string
	}{
		{name: "legacy", ownership: ""},
		{name: "custom", ownership: metarecord.RunnerOwnershipCustom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testSupervisedInspectionMarkerReconcilesNonManagedBinding(t, tc.ownership)
		})
	}
}

func TestGuardianInspectionWorkerRejectsMissingAuthenticatedChild(t *testing.T) {
	fixture := workerstart.WithExitProof(t, metarecord.RunnerOwnershipManaged, inspectioncontract.WorkerExitProofGuardianWaitV1)
	if err := fixture.Operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	var nativeStarts atomic.Int32
	err := runInspectionWorkerOperationModeWithLifetime(fixture.Store.Root, fixture.Operation.Request().TaskID, true, nil, Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Environment:     os.Environ(),
		PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
			nativeStarts.Add(1)
			return providercandidate.ProfileCandidate{}, errors.New("unexpected native inspection")
		},
	}, fixture.Store)
	if inspectionresult.Stage(err, "unknown") != "open-lifetime" || nativeStarts.Load() != 0 {
		t.Fatalf("guardian-contract worker accepted an unauthenticated launch: error=%v native_starts=%d", err, nativeStarts.Load())
	}
	workerstart.RequireUnclaimed(t, fixture.Store, fixture.Operation.Request().TaskID)
	log, err := os.ReadFile(fixture.LogPath)
	if err != nil || len(log) != 0 {
		t.Fatalf("unauthenticated worker touched its supervisor: log=%q error=%v", log, err)
	}
}

func testSupervisedInspectionMarkerReconcilesNonManagedBinding(t *testing.T, ownership string) {
	t.Helper()
	fixture := workerstart.New(t, ownership)
	taskID := fixture.Operation.Request().TaskID
	if err := fixture.Operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	if closeErr := fixture.Operation.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err := os.WriteFile(filepath.Join(fixture.Store.Root, ".supervisor", "bootstrap.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	var nativeStarts atomic.Int32
	err := runInspectionWorkerOperationModeWithLifetime(fixture.Store.Root, taskID, true, nil, Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Environment:     os.Environ(),
		PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
			nativeStarts.Add(1)
			return providercandidate.ProfileCandidate{}, errors.New("native inspection crossed reconciliation guard")
		},
		SupervisorOptions: pueue.Options{
			Environment:        fixture.SupervisorEnvironment,
			ObservationTimeout: time.Second,
		},
	}, fixture.Store)
	if !errors.Is(err, admissionfailure.ErrInspectionWorkerUnavailable) {
		t.Fatalf("marker bypass returned %v, want fixed worker error", err)
	}
	if got := nativeStarts.Load(); got != 0 {
		t.Fatalf("non-managed marker reached native inspection %d times", got)
	}
	workerstart.RequireUnclaimed(t, fixture.Store, taskID)

	data, readErr := os.ReadFile(fixture.LogPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if calls := strings.Count(string(data), "arg=status\n"); calls != 1 {
		t.Fatalf("non-managed marker skipped exact reconciliation: status calls=%d log=%s", calls, data)
	}
}
