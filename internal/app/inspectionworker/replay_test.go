package inspectionworker_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspect"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionreplay"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun"
	"github.com/hishamkaram/delegation-layer/internal/admission/submission"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/upgradefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectiontasks"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
	runnerselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection"
	testpaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"

	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"

	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"

	"github.com/hishamkaram/delegation-layer/internal/app/inspectionlaunch"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestQueuedInspectionWorkerAcceptsAuthorizedUpgradeAfterOldBinaryRemoval(t *testing.T) {
	fixture := upgradefixture.NewQueuedInspectionUpgradeFixture(t)
	operation, err := inspectionop.LoadOperation(fixture.Store, fixture.Request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	target, err := runnerrepair.PlanQueuedRunnerRepairTarget(fixture.Replacement.NewRunner)
	if err != nil {
		t.Fatal(err)
	}
	if err = inspectionlaunch.ValidateExecutable(context.Background(), fixture.Store.Root, operation, operation.Request().Binding, fixture.Replacement.NewRunner, target); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unrecorded managed successor was accepted: %v", err)
	}
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}
	if err = runnerrepair.AuthorizeQueuedInspectionRunnerUpgrade(context.Background(), fixture.Store, fixture.Replacement, target); err != nil {
		t.Fatalf("managed queue migration was not durably authorized: %v", err)
	}
	if err = os.Remove(fixture.OldRunner); err != nil {
		t.Fatal(err)
	}
	operation, err = inspectionop.LoadOperation(fixture.Store, fixture.Request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err = inspectionlaunch.ValidateExecutable(context.Background(), fixture.Store.Root, operation, operation.Request().Binding, fixture.Replacement.NewRunner, target); err != nil {
		t.Fatalf("verified managed successor failed after old worker removal: %v", err)
	}
}

type inspectionReplayFixture struct {
	store      *taskdir.Store
	request    taskspec.TaskRecord
	supervisor *pueue.Client
	logPath    string
	binding    inspectioncontract.Binding
	oldRunner  string
	oldDigest  string
	newRunner  string
	newDigest  string
	candidate  providercandidate.ProfileCandidate
}

type inspectionReplayFixtureOptions struct {
	legacyWorker bool
	ownership    string
	missingProof bool
	failedProof  bool
}

func newCompletedManagedInspectionReplayFixture(t *testing.T) inspectionReplayFixture {
	t.Helper()
	fixture := newInspectionReplayFixture(t, inspectionReplayFixtureOptions{ownership: metarecord.RunnerOwnershipManaged})
	if err := os.Remove(fixture.oldRunner); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func newInspectionReplayFixture(t *testing.T, options inspectionReplayFixtureOptions) inspectionReplayFixture {
	t.Helper()
	store := inspectionfixture.NewInspectionStore(t)
	request := inspectionfixture.NewInspectionRequest(t, store)
	supervisor, logPath := inspectionfixture.NewBlockingSupervisor(t, store.RootID)

	oldSource := filepath.Join(testpaths.CanonicalTempDir(t), "delegate-run")
	if options.legacyWorker {
		oldSource = filepath.Join(store.Root, ".supervisor", "delegate-run")
	}
	execfixture.WriteExecutable(t, oldSource, "old inspection worker")
	oldRunner := oldSource
	oldDigest := strings.Repeat("b", 64) // historical executable identity data
	helper := filepath.Join(testpaths.CanonicalTempDir(t), "inspection-helper")
	execfixture.WriteExecutable(t, helper, "inspection helper")
	definition := providerinspection.InspectionDefinition{
		Revision: "fixture-inspection-v1", Executable: helper,
		ExecutableSHA256: strings.Repeat("a", 64), // historical executable identity data
		Arguments:        []string{"--fixed"}, Directory: request.CanonicalCwd,
		Environment: []string{"LANG=C"}, OutputLimit: 4096,
		Project: func([]byte) (json.RawMessage, error) {
			return nil, errors.New("completed replay unexpectedly ran the inspection projector")
		},
	}
	definition, definitionSHA, err := definition.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	openedAt := time.Now().UTC()
	operation, err := inspectionop.OpenOperation(store, request, inspectioncontract.Binding{
		DefinitionRevision: definition.Revision, DefinitionSHA256: definitionSHA,
		HelperExecutable: helper, HelperSHA256: definition.ExecutableSHA256,
		WorkerExecutable: oldRunner, WorkerSHA256: oldDigest,
		RunnerOwnership: options.ownership,
		Environment:     definition.Environment,
		Supervisor:      supervisor.Binding(),
	}, openedAt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	completeInspectionReplayFixture(t, operation, openedAt, options)
	binding := operation.Request().Binding
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}

	newSource := filepath.Join(testpaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, newSource, "new inspection worker")
	newRunner := newSource
	newDigest := strings.Repeat("c", 64) // historical executable identity data
	return inspectionReplayFixture{
		store: store, request: request, supervisor: supervisor, logPath: logPath,
		binding: binding, oldRunner: oldRunner, oldDigest: oldDigest,
		newRunner: newRunner, newDigest: newDigest,
		candidate: providercandidate.ProfileCandidate{Directory: request.CanonicalCwd, Inspection: &definition},
	}
}

func completeInspectionReplayFixture(t *testing.T, operation *inspectionop.Operation, openedAt time.Time, options inspectionReplayFixtureOptions) {
	t.Helper()
	submission, err := operation.ClaimSubmissionContext(context.Background(), openedAt.Add(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err = submission.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	startedAt := openedAt.Add(2 * time.Millisecond)
	start, err := operation.ClaimStart(startedAt)
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	completedAt := openedAt.Add(3 * time.Millisecond)
	if err = operation.Complete(inspectioncontract.ResultEligible, []byte(`{"eligible":true}`), completedAt); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceipt(17); err != nil {
		t.Fatal(err)
	}
	if !options.missingProof {
		if err = operation.RecordWorkerExitContext(t.Context(), 17, !options.failedProof); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAdmissionInspectionReplayAcceptsCompletedManagedSuccessor(t *testing.T) {
	fixture := newCompletedManagedInspectionReplayFixture(t)
	binding := fixture.binding
	binding.WorkerExecutable = fixture.newRunner
	binding.WorkerSHA256 = fixture.newDigest
	replayed, err := inspectionreplay.OpenInspectionOperationContext(t.Context(), fixture.store, fixture.request, binding, time.Now().UTC())
	if err != nil {
		t.Fatalf("completed operation could not be reopened after worker upgrade: %v", err)
	}
	defer func() {
		if closeErr := replayed.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if replayed.Request().Binding.WorkerExecutable != fixture.oldRunner || replayed.Request().Binding.WorkerSHA256 != fixture.oldDigest {
		t.Fatal("replay changed the immutable worker binding")
	}
	if authorized, authErr := replayed.ManagedWorkerUpgradeAuthorizedContext(context.Background()); authErr != nil || authorized {
		t.Fatalf("completed replay unexpectedly depended on queue authorization: authorized=%v err=%v", authorized, authErr)
	}
	meta := &metarecord.MetaRecord{
		RunnerExecutable: fixture.newRunner,
		RunnerOwnership:  metarecord.RunnerOwnershipManaged,
		SupervisorConfig: fixture.binding.Supervisor,
	}
	td := &taskdir.TaskDir{Dir: filepath.Join(fixture.store.Root, "tasks", fixture.request.TaskID)}
	if err = submission.ValidateInspectionSubmissionRunner(replayed, fixture.store, td, &fixture.request, meta, fixture.newRunner, fixture.newRunner); err != nil {
		t.Fatalf("ordinary task replay rejected its completed managed inspection proof: %v", err)
	}

	before, err := os.ReadFile(fixture.logPath)
	if err != nil {
		t.Fatal(err)
	}
	facts, _, err := inspectionrun.RunInspection(replayed, fixture.supervisor, fixture.newRunner, fixture.store.Root, stagefixture.DiscardStageCleanup)
	if err != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("completed submitted operation facts=%s err=%v", facts, err)
	}
	after, err := os.ReadFile(fixture.logPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("replay launched or inspected another worker: before=%q after=%q", before, after)
	}
}

func TestPremetadataLegacyInspectionReplayUsesSelectedInstalledRunner(t *testing.T) {
	for _, unselected := range []bool{false, true} {
		name := "selected installation"
		if unselected {
			name = "explicit unselected runner"
		}
		t.Run(name, func(t *testing.T) {
			checkPremetadataLegacyInspectionReplaySelection(t, unselected)
		})
	}
}

func checkPremetadataLegacyInspectionReplaySelection(t *testing.T, unselected bool) {
	t.Helper()
	fixture := newInspectionReplayFixture(t, inspectionReplayFixtureOptions{legacyWorker: true})
	selection := supervisorconfig.AdmissionSelection{}
	if unselected {
		selection.Runner = filepath.Join(testpaths.CanonicalTempDir(t), "unselected-runner")
		execfixture.WriteExecutable(t, selection.Runner, "unselected inspection runner")
	}
	options := inspect.InspectionOptions{
		ReportStageCleanup: stagefixture.DiscardStageCleanup,
		Runner:             selection.Runner, DefaultRunner: fixture.newRunner,
		RunnerOwnership: runnerselection.RequestedRunnerOwnership(selection),
	}
	before := inspectionReplayRecords(t, fixture)
	logBefore, err := os.ReadFile(fixture.logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, removeOld := range []bool{false, true} {
		if removeOld {
			if err = os.Remove(fixture.oldRunner); err != nil {
				t.Fatal(err)
			}
		}
		assertPremetadataLegacyInspectionReplayFacts(t, fixture, options, unselected)
		if after := inspectionReplayRecords(t, fixture); !maps.Equal(before, after) {
			t.Fatal("premetadata replay changed sealed inspection records")
		}
		inspectiontasks.RequireNone(t, fixture.store)
	}
	logAfter, err := os.ReadFile(fixture.logPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(logBefore) != string(logAfter) {
		t.Fatal("completed legacy replay launched a supervisor command")
	}
}

func assertPremetadataLegacyInspectionReplayFacts(t *testing.T, fixture inspectionReplayFixture, options inspect.InspectionOptions, unselected bool) {
	t.Helper()
	facts, _, replayErr := inspect.InspectProviderContext(t.Context(), options, fixture.store, fixture.request, fixture.candidate, fixture.supervisor, true)
	if unselected {
		if !errors.Is(replayErr, task.ErrEvidenceFault) {
			t.Errorf("unselected runner error=%v, want evidence fault", replayErr)
		}
	} else if replayErr != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Errorf("premetadata completed legacy replay: facts=%s err=%v", facts, replayErr)
	}
}

func TestPremetadataLegacyInspectionReplayRequiresCompleteMatchingProof(t *testing.T) {
	for _, test := range []struct {
		name    string
		options inspectionReplayFixtureOptions
		change  func(*inspectioncontract.Binding, *taskspec.TaskRecord)
	}{
		{name: "complete legacy proof", options: inspectionReplayFixtureOptions{legacyWorker: true}},
		{name: "custom binding", options: inspectionReplayFixtureOptions{legacyWorker: true, ownership: metarecord.RunnerOwnershipCustom}},
		{name: "blank nonlegacy worker"},
		{name: "completion without exit proof", options: inspectionReplayFixtureOptions{legacyWorker: true, missingProof: true}},
		{name: "failed worker proof", options: inspectionReplayFixtureOptions{legacyWorker: true, failedProof: true}},
		{name: "helper drift", options: inspectionReplayFixtureOptions{legacyWorker: true}, change: func(binding *inspectioncontract.Binding, _ *taskspec.TaskRecord) {
			binding.HelperExecutable += "-changed"
		}},
		{name: "definition drift", options: inspectionReplayFixtureOptions{legacyWorker: true}, change: func(binding *inspectioncontract.Binding, _ *taskspec.TaskRecord) {
			binding.DefinitionSHA256 = strings.Repeat("d", 64)
		}},
		{name: "environment drift", options: inspectionReplayFixtureOptions{legacyWorker: true}, change: func(binding *inspectioncontract.Binding, _ *taskspec.TaskRecord) {
			binding.Environment = []string{"LANG=changed"}
		}},
		{name: "supervisor drift", options: inspectionReplayFixtureOptions{legacyWorker: true}, change: func(binding *inspectioncontract.Binding, _ *taskspec.TaskRecord) {
			binding.Supervisor.Endpoint += "-changed"
		}},
		{name: "logical request drift", options: inspectionReplayFixtureOptions{legacyWorker: true}, change: func(_ *inspectioncontract.Binding, request *taskspec.TaskRecord) {
			request.BudgetNanos = int64(2 * time.Minute)
			request.RequestedConfig.Budget = "2m0s"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newInspectionReplayFixture(t, test.options)
			before := inspectionReplayRecords(t, fixture)
			binding := fixture.binding
			// Open is downstream of installation selection; the higher consumer
			// test above covers truthful managed/custom selection at that boundary.
			runner, err := installedrunner.ResolveRunner("", fixture.newRunner)
			if err != nil {
				t.Fatal(err)
			}
			binding.WorkerExecutable, binding.RunnerOwnership = runner, metarecord.RunnerOwnershipManaged
			binding.WorkerExitProof = inspectioncontract.WorkerExitProofGuardianWaitV1
			request := fixture.request
			if test.change != nil {
				test.change(&binding, &request)
			}
			replayed, replayErr := inspectionreplay.OpenInspectionOperationContext(t.Context(), fixture.store, request, binding, time.Now().UTC())
			assertInspectionReplayOpenResult(t, replayed, replayErr, test.name == "complete legacy proof")
			if after := inspectionReplayRecords(t, fixture); !maps.Equal(before, after) {
				t.Fatal("replay changed immutable inspection request or proof")
			}
			inspectiontasks.RequireNone(t, fixture.store)
		})
	}
}

func assertInspectionReplayOpenResult(t *testing.T, replayed *inspectionop.Operation, replayErr error, wantSuccess bool) {
	t.Helper()
	if replayed != nil {
		if err := replayed.Close(); err != nil {
			t.Error(err)
		}
	}
	if wantSuccess {
		if replayErr != nil {
			t.Errorf("completed legacy proof could not be reopened before task creation: %v", replayErr)
		}
	} else if !errors.Is(replayErr, task.ErrEvidenceFault) {
		t.Errorf("changed or unproven replay error=%v, want evidence fault", replayErr)
	}
}

func inspectionReplayRecords(t *testing.T, fixture inspectionReplayFixture) map[string]string {
	t.Helper()
	directory := filepath.Join(fixture.store.Root, "inspections", fixture.request.TaskID)
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	records := make(map[string]string)
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(directory, entry.Name()))
		if readErr != nil {
			t.Fatal(readErr)
		}
		records[entry.Name()] = string(data)
	}
	return records
}
