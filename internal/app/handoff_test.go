package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	admissioninspectionproof "github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/migrationtarget"
	modelfixture "github.com/hishamkaram/delegation-layer/internal/app/modeldiscovery/testsupport"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentrouting"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalgroup"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectioncandidate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectiontasks"
	probelog "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulingreceipt"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	supervisorcontinuation "github.com/hishamkaram/delegation-layer/internal/supervisor/continuation"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	supervisorsetup "github.com/hishamkaram/delegation-layer/internal/supervisor/setup"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestExternalInspectionHandoffPublicConsumersPreserveUnobservableLegacyWork(t *testing.T) {
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	assertSupervisorProbeTestNoAdmissionAuthority(t, store)
	external, legacy, externalLog := newExternalInspectionHandoffFixture(t, store)
	externalCalls := testfile.Read(t, externalLog)
	operation := pollfixture.NewInspectionPollTestOperation(t, store, external)
	startExternalHandoffInspection(t, operation)
	requestBefore := operation.Request()
	requestPath := filepath.Join(store.Root, "inspections", requestBefore.TaskID, "request.json")
	requestBytes := testfile.Read(t, requestPath)
	privateBase := filepath.Dir(current.Binding().ConfigPath)
	identityPath := filepath.Join(privateBase, "daemon.identity.json")
	identityBytes := testfile.Read(t, identityPath)
	var destructiveControl atomic.Bool
	deps.SupervisorOptions.Observer = func(event queueprotocol.CommandEvent) {
		for _, command := range []string{"shutdown", "kill", "remove", "restart", "edit"} {
			if slices.Contains(event.Argv, command) {
				destructiveControl.Store(true)
			}
		}
	}

	before := supervisorCommand(Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "status"}}}, deps)
	assertHandoffSupervisorResult(t, before, "external", "run_supervisor_migrate")
	if before.response.SupervisorControl.ActiveWork != "unknown" || before.response.SupervisorControl.LegacyReachability != "not_managed" {
		t.Fatalf("external status claimed an observation: %+v", before.response.SupervisorControl)
	}
	migrated := supervisorCommand(Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "migrate"}}}, withSupervisorProbeRouting(t, deps, owner))
	assertHandoffSupervisorResult(t, migrated, "migrated", "retry_dispatch")
	if migrated.response.SupervisorControl.ActiveWork != "unknown" || migrated.response.SupervisorControl.LegacyReachability != "not_managed" {
		t.Fatalf("routing handoff claimed empty queues: %+v", migrated.response.SupervisorControl)
	}
	readiness, err := (supervisorcontrol.ControlRuntime{Options: deps.SupervisorOptions, Lookup: deps.supervisorLookup()}).ObserveAdmission(t.Context(), store)
	if err != nil || readiness != supervisorprivateadmission.AdmissionReady {
		t.Fatalf("migration did not complete private admission: readiness=%v err=%v", readiness, err)
	}
	if recorded, err := supervisorscheduling.OrdinarySchedulingRecorded(store.Root, current.RuntimeBinding()); err != nil || !recorded {
		t.Fatalf("migration did not authorize runtime scheduling: recorded=%t err=%v", recorded, err)
	}
	schedulingPath := schedulingreceipt.Path(store.Root)
	schedulingBytes := testfile.Read(t, schedulingPath)
	after := supervisorCommand(Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "status"}}}, deps)
	assertUnobservableExternalInspectionFact(t, after, requestBefore.TaskID)
	assertUnobservableExternalInspectionBlocksMaintenance(t, after.response.SupervisorControl, requestBefore.TaskID)
	testfile.Require(t, schedulingPath, schedulingBytes)
	assertExternalHandoffHead(t, store, legacy, current.Binding())
	testfile.Require(t, requestPath, requestBytes)
	testfile.Require(t, identityPath, identityBytes)
	testfile.Require(t, externalLog, externalCalls)
	probelog.RequireStarts(t, privateBase, 1)
	if destructiveControl.Load() {
		t.Fatal("routing handoff invoked a destructive supervisor control")
	}
	finishExternalHandoffInspection(t, store, requestBefore)
}

func assertUnobservableExternalInspectionFact(t *testing.T, result commandResult, id string) {
	t.Helper()
	var fact *controlfact.ControlFactError
	if result.code != 1 || !errors.As(result.err, &fact) || fact.ResourceKind != "inspection" || fact.ResourceID != id || fact.Name != ".lifetime-owner.lock" || fact.ReasonCode != "missing_evidence_record" || !errors.Is(result.err, task.ErrEvidenceFault) {
		t.Fatalf("unobservable legacy inspection lost its named refusal: code=%d error=%v", result.code, result.err)
	}
}

func assertUnobservableExternalInspectionBlocksMaintenance(t *testing.T, control *controlresponse.SupervisorControl, id string) {
	t.Helper()
	if control.ObservedAt == "" || control.State != "unavailable" || control.MigrationReadiness != "unknown" || control.ActiveWork != "none" || control.FirstBlocker == nil || control.NextAction != "stop_and_report" {
		t.Fatalf("status treated unobservable legacy work as settleable or closed: %+v", control)
	}
	blocker := control.FirstBlocker
	if blocker.Kind != "inspection" || blocker.OperationID != id || blocker.ReasonCode != "missing_evidence_record" || blocker.NextAction != "stop_and_report" {
		t.Fatalf("status lost the exact unobservable external inspection: %+v", blocker)
	}
}

func TestExternalInspectionHandoffKeepsCommittedReportWhenAdmissionFails(t *testing.T) {
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	_, legacy, externalLog := newExternalInspectionHandoffFixture(t, store)
	externalCalls := testfile.Read(t, externalLog)
	// Migration can commit independently of a later ordinary-admission read
	// fault. A directory cannot serve as its scheduling evidence record.
	if err := os.Mkdir(schedulingreceipt.Path(store.Root), 0o700); err != nil {
		t.Fatal(err)
	}
	result := supervisorCommand(Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "migrate"}}}, withSupervisorProbeRouting(t, deps, owner))
	control := result.response.SupervisorControl
	if result.code != 1 || result.err == nil || control == nil || control.State != "migrated" || control.MigrationPhase != "complete" || control.NextAction != "stop_and_report" {
		t.Fatalf("post-commit admission failure lost migration facts: code=%d control=%+v err=%v", result.code, control, result.err)
	}
	assertExternalHandoffHead(t, store, legacy, current.Binding())
	testfile.Require(t, externalLog, externalCalls)
	probelog.RequireStarts(t, filepath.Dir(current.Binding().ConfigPath), 1)
}

func TestExternalInspectionHandoffRetryKeepsPublishedTarget(t *testing.T) {
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	_, legacy, externalLog := newExternalInspectionHandoffFixture(t, store)
	externalCalls := testfile.Read(t, externalLog)
	successor := supervisorgeneration.InspectionGroup(store.RootID, current.Binding())
	// Model a crash after the private owner and pending edge are durable, but
	// before the inspection journal commits its new head.
	if err := inspectiongroup.PrepareGroupMigration(t.Context(), store, legacy, successor); err != nil {
		t.Fatal(err)
	}
	staged := installedGenerationCandidate(t, store, current.Binding())
	if staged == current.Binding() {
		t.Fatal("fixture did not stage a different installation")
	}
	deps.InitialSupervisorExecutable = staged.ClientExecutable
	result := supervisorCommand(Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "migrate"}}}, withSupervisorProbeRouting(t, deps, owner))
	assertHandoffSupervisorResult(t, result, "migrated", "retry_dispatch")
	assertExternalHandoffHead(t, store, legacy, current.Binding())
	published, found, err := bindingrecord.Read(store.Root)
	if err != nil || !found || published != current.Binding() {
		t.Fatalf("handoff selected staged bytes over its published owner: found=%t binding=%+v err=%v", found, published, err)
	}
	testfile.Require(t, externalLog, externalCalls)
	probelog.RequireStarts(t, filepath.Dir(current.Binding().ConfigPath), 1)
}

func TestExternalInspectionHandoffCreatesPrivateSupervisorForExternalOnlyRoot(t *testing.T) {
	store, deps, owner := newColdSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	_, legacy, externalLog := newExternalInspectionHandoffFixture(t, store)
	externalCalls := testfile.Read(t, externalLog)
	privateBase := filepath.Join(store.Root, ".supervisor")
	if len(owner.DaemonWaits()) != 0 {
		t.Fatal("cold target already started a daemon")
	}
	if _, err := os.Stat(privateBase); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("external-only fixture already contains private state: %v", err)
	}
	before := supervisorCommand(Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "status"}}}, deps)
	assertHandoffSupervisorResult(t, before, "external", "run_supervisor_migrate")
	if _, err := os.Stat(privateBase); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("status created private state: %v", err)
	}
	migrated := supervisorCommand(Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "migrate"}}}, deps)
	assertHandoffSupervisorResult(t, migrated, "migrated", "retry_dispatch")
	published, found, err := bindingrecord.Read(store.Root)
	if err != nil || !found {
		t.Fatalf("external-only handoff did not publish a private owner: found=%t err=%v", found, err)
	}
	assertExternalHandoffHead(t, store, legacy, published)
	probelog.RequireStarts(t, privateBase, 1)
	testfile.Require(t, externalLog, externalCalls)
	complete, err := generationhistory.Complete(store.Root, published)
	if err != nil || !complete {
		t.Fatalf("new private owner is not complete: complete=%t err=%v", complete, err)
	}
}

func TestExternalInspectionHandoffPreservesOrdinaryTasksAndLateAdmission(t *testing.T) {
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	external, legacy, _ := newExternalInspectionHandoffFixture(t, store)
	operation := pollfixture.NewInspectionPollTestOperation(t, store, external)
	startExternalHandoffInspection(t, operation)
	request := operation.Request().Task
	request.TaskID = strings.Repeat("b", 32)
	created := createExternalHandoffTask(t, store, request, external.Binding())
	metaPath := filepath.Join(created.Dir, "meta.json")
	metaBefore := testfile.Read(t, metaPath)
	result := supervisorCommand(Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "migrate"}}}, withSupervisorProbeRouting(t, deps, owner))
	assertHandoffSupervisorResult(t, result, "migrated", "retry_dispatch")
	assertExternalHandoffHead(t, store, legacy, current.Binding())

	finishExternalHandoffTask(t, created, external.Binding())
	finishExternalHandoffInspection(t, store, operation.Request())
	// The old inspection can finish admission after the routing head commits.
	// Its new ordinary record must retain the inspection's external binding.
	late := createExternalHandoffTask(t, store, operation.Request().Task, external.Binding())
	finishExternalHandoffTask(t, late, external.Binding())
	testfile.Require(t, metaPath, metaBefore)
	rebound, err := supervisorcontinuation.RebindContinuation(t.Context(), store.Root, external.Binding(), continuationSupervisorOptions(deps))
	if err != nil || rebound != external.Binding() {
		t.Fatalf("historical continuation changed supervisors: binding=%+v err=%v", rebound, err)
	}
}

func TestExternalInspectionHandoffAdoptsLegacyPrivateOwner(t *testing.T) {
	store, _, current := newSupervisorProbeTestFixture(t)
	_, legacy, _ := newExternalInspectionHandoffFixture(t, store)
	base := filepath.Dir(current.Binding().ConfigPath)
	identity := generationrecord.IdentityFor(current.Binding())
	identityBytes, err := controlrecord.MarshalCanonical(identity)
	if err != nil {
		t.Fatal(err)
	}
	identityPath := filepath.Join(base, "daemon.identity.json")
	if err = os.WriteFile(identityPath, identityBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(base, "supervisor.identity.json")); err != nil {
		t.Fatal(err)
	}
	err = pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		return supervisorprivateadmission.HandoffExternalInspectionGroup(ctx, store, current, legacy, supervisorgeneration.InspectionGroup(store.RootID, current.Binding()))
	})
	if err != nil {
		t.Fatalf("legacy private owner was not adopted: %v", err)
	}
	assertExternalHandoffHead(t, store, legacy, current.Binding())
	testfile.Require(t, identityPath, identityBytes)
	complete, err := generationhistory.Complete(store.Root, current.Binding())
	if err != nil || !complete {
		t.Fatalf("handoff committed before private lifecycle completion: complete=%t err=%v", complete, err)
	}
	probelog.RequireStarts(t, base, 1)
}

func TestExternalInspectionHandoffRejectsWrongSuccessorBeforePublication(t *testing.T) {
	store, _, current := newSupervisorProbeTestFixture(t)
	_, legacy, _ := newExternalInspectionHandoffFixture(t, store)
	successor := supervisorgeneration.InspectionGroup(store.RootID, current.Binding())
	successor.Supervisor.ClientSHA256 = taskdigest.ComputeSHA256([]byte("not the selected client"))
	err := pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		return supervisorprivateadmission.HandoffExternalInspectionGroup(ctx, store, current, legacy, successor)
	})
	if !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unbound successor error = %v", err)
	}
	head, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), store)
	if err != nil || migrated || head != legacy {
		t.Fatalf("unbound successor changed the head: migrated=%t head=%+v err=%v", migrated, head, err)
	}
	for _, name := range []string{"migration.json", "migration-complete.json"} {
		if _, err = os.Stat(filepath.Join(store.Root, "inspection-group", name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unbound successor published %s: %v", name, err)
		}
	}
}

func TestExternalInspectionHandoffPreservesCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, canceled := range []context.Context{nil, ctx} {
		if _, err := migrationtarget.PrepareHandoffWithLock(canceled, "", (Dependencies{ResourceChecker: resourcecheck.Clear()}).supervisorLookup(), pueue.Options{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("prepare error = %v", err)
		}
		if err := supervisorprivateadmission.HandoffExternalInspectionGroup(canceled, nil, nil, grouprecord.GroupRequestRecord{}, grouprecord.GroupRequestRecord{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("handoff error = %v", err)
		}
	}
}

func newExternalInspectionHandoffFixture(t *testing.T, store *taskdir.Store) (*pueue.Client, grouprecord.GroupRequestRecord, string) {
	t.Helper()
	client, logPath, _ := runtimefixture.NewUncertainGroupSupervisorWithConfigAndTimeout(t, store.RootID, "", 10*time.Second)
	probefixture.SettleSupervisorProbeTestClient(t, client, nil)
	group, err := inspectiongroup.OpenGroup(store, client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	request := group.Request()
	if err = group.Close(); err != nil {
		t.Fatal(err)
	}
	return client, request, logPath
}

func assertHandoffSupervisorResult(t *testing.T, result commandResult, state, action string) {
	t.Helper()
	if result.code != 0 || result.err != nil || result.response.SupervisorControl == nil {
		t.Fatalf("supervisor command failed: code=%d err=%v response=%+v", result.code, result.err, result.response)
	}
	if got := result.response.SupervisorControl; got.State != state || got.NextAction != action {
		t.Fatalf("supervisor control = %+v, want state=%s action=%s", got, state, action)
	}
}

func assertExternalHandoffHead(t *testing.T, store *taskdir.Store, legacy grouprecord.GroupRequestRecord, binding supervisorref.SupervisorRef) {
	t.Helper()
	head, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), store)
	if err != nil || !migrated || head != supervisorgeneration.InspectionGroup(store.RootID, binding) {
		t.Fatalf("handoff head = %+v migrated=%t err=%v", head, migrated, err)
	}
	seed, err := inspectiongroup.ReadGroupRequest(t.Context(), store)
	if err != nil || seed != legacy {
		t.Fatalf("handoff rewrote the historical root: seed=%+v err=%v", seed, err)
	}
	for _, name := range []string{"migration.json", "legacy-supervisor.json", "migration-history.json"} {
		if _, err = os.Stat(filepath.Join(store.Root, ".supervisor", name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("journal routing handoff created private migration state %s: %v", name, err)
		}
	}
}

func startExternalHandoffInspection(t *testing.T, operation *inspectionop.Operation) {
	t.Helper()
	now := time.Now().UTC()
	submission, err := operation.ClaimSubmission(now)
	if err != nil {
		t.Fatal(err)
	}
	if err = submission.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	start, err := operation.ClaimStart(now)
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if _, _, err = operation.ReadWorkerResultContext(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("fixture inspection is not unfinished: %v", err)
	}
}

func finishExternalHandoffInspection(t *testing.T, store *taskdir.Store, request contract.RequestRecord) {
	t.Helper()
	historical, err := inspectiongroup.OpenGroupHistorical(t.Context(), store, request.Binding.Supervisor)
	if err != nil {
		t.Fatalf("historical group became unusable: %v", err)
	}
	if err = historical.Close(); err != nil {
		t.Fatal(err)
	}
	operation, err := inspectionop.LoadOperationContext(t.Context(), store, request.TaskID)
	if err != nil {
		t.Fatalf("active external inspection became unusable: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if !reflect.DeepEqual(operation.Request(), request) {
		t.Fatal("handoff replaced an active inspection's immutable request")
	}
	if err = operation.Complete(contract.ResultEligible, []byte(`{"eligible":true}`), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordWorkerSuccessContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	result, succeeded, err := operation.ReadWorkerResultContext(t.Context())
	if err != nil || !succeeded || result == nil || result.Reason != contract.ResultEligible {
		t.Fatalf("historical external completion was rejected: result=%+v succeeded=%t err=%v", result, succeeded, err)
	}
	assertExternalHandoffAdmission(t, operation)
}

func assertExternalHandoffAdmission(t *testing.T, operation *inspectionop.Operation) {
	t.Helper()
	facts, recorded, terminal, err := admissioninspectionproof.RecordedInspectionFacts(t.Context(), operation)
	if err != nil || !recorded || !terminal || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("historical admission replay failed: recorded=%t terminal=%t facts=%s err=%v", recorded, terminal, facts, err)
	}
}

func createExternalHandoffTask(t *testing.T, store *taskdir.Store, request taskspec.TaskRecord, supervisor supervisorref.SupervisorRef) *taskdir.TaskDir {
	t.Helper()
	digest := taskdigest.ComputeSHA256([]byte("handoff-effective"))
	meta := &metarecord.MetaRecord{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: request.TaskID,
		RequestedConfig: request.RequestedConfig,
		EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: digest},
		Containment:     "fixture-only", Approval: "never", ProviderExecutable: "/usr/bin/true", ProviderVersion: "fixture-v1",
		RunnerOwnership: metarecord.RunnerOwnershipManaged, PublisherBuild: "handoff-test", PublisherVersion: "handoff-test",
		Environment: []string{"LANG=C"}, EnvironmentRecorded: true, Predicate: predicateref.FixturePredicateRef(),
		SupervisorConfig: supervisor, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	td, err := store.CreateTask(request.TaskID, &request, []byte("inspection brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	submission, err := td.PrepareSubmission(supervisor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := submission.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	if err = submission.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = submission.Release(); err != nil {
		t.Fatal(err)
	}
	return td
}

func finishExternalHandoffTask(t *testing.T, td *taskdir.TaskDir, supervisor supervisorref.SupervisorRef) {
	t.Helper()
	_, meta, err := td.PreparedRecords()
	if err != nil || meta == nil || meta.SupervisorConfig != supervisor {
		t.Fatalf("ordinary task lost its external binding: meta=%+v err=%v", meta, err)
	}
	if _, err = td.ReadSubmission(); err != nil {
		t.Fatal(err)
	}
	sealExternalHandoffTask(t, td)
	outcome, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef())
	if err != nil || cleanupErr != nil || outcome == nil {
		t.Fatalf("historical ordinary task could not publish: outcome=%+v cleanup=%v err=%v", outcome, cleanupErr, err)
	}
	inspected, err := td.Inspect()
	if err != nil || inspected == nil || inspected.Publication != task.PublicationCommitted {
		t.Fatalf("historical ordinary publication not readable: inspection=%+v err=%v", inspected, err)
	}
}

func sealExternalHandoffTask(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	start, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := start.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStarted(1); err != nil {
		t.Fatal(err)
	}
	if err = td.WriteRawFiles("answer\n", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = start.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestAdmissionConsumersAutoHandoffExternalInspectionJournal(t *testing.T) {
	for _, test := range []struct {
		name string
		run  func(*testing.T, *taskdir.Store, Dependencies, supervisorref.SupervisorRef)
	}{
		{name: "dispatch", run: runExternalHandoffDispatchAdmission},
		{name: "models", run: runExternalHandoffModelsAdmission},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, deps, current, legacy, externalLog, externalBefore, requestBefore := newAdmissionExternalHandoffFixture(t)
			test.run(t, store, deps, current)
			assertAdmissionExternalHandoff(t, store, legacy, current, externalLog, externalBefore, requestBefore)
		})
	}
}

func TestAdmissionHandoffUsesPublishedPrivateOwnerWhenWarm(t *testing.T) {
	store, deps, initial, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	prepared, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	if err != nil || prepared == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", prepared, err)
	}
	privateBinding := prepared.Binding()
	if closeErr := prepared.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if privateBinding != initial.Binding() {
		t.Fatalf("initial admission changed the published private owner: got=%+v want=%+v", privateBinding, initial.Binding())
	}

	_, legacy, externalLog := newExternalInspectionHandoffFixture(t, store)
	externalCalls := testfile.Read(t, externalLog)
	requestPath := filepath.Join(store.Root, "inspection-group", "request.json")
	requestBefore := testfile.Read(t, requestPath)

	admitted, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	if err != nil || admitted == nil {
		t.Fatalf("warm private admission did not hand off the external journal: client=%v err=%v", admitted, err)
	}
	t.Cleanup(func() {
		if closeErr := admitted.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if admitted.Binding() != privateBinding {
		t.Fatalf("warm handoff selected a different private owner: got=%+v want=%+v", admitted.Binding(), privateBinding)
	}
	testfile.Require(t, externalLog, externalCalls)
	testfile.Require(t, requestPath, requestBefore)
	assertExternalHandoffHead(t, store, legacy, privateBinding)
}

func TestAdmissionHandoffBootstrapsExternalOnlyRoot(t *testing.T) {
	store, deps, owner := newColdSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	_, legacy, externalLog := newExternalInspectionHandoffFixture(t, store)
	externalCalls := testfile.Read(t, externalLog)

	privateBase := filepath.Join(store.Root, ".supervisor")
	if len(owner.DaemonWaits()) != 0 {
		t.Fatal("cold target already started a daemon")
	}
	if _, err := os.Stat(privateBase); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("external-only fixture already contains private state: %v", err)
	}

	admitted, err := supervisorsetup.PrepareAdmissionSupervisorContext(t.Context(), supervisorAdmissionSelection(Arguments{}, deps.withCapturedEnvironment()), supervisorAdmissionOptions(deps, deps.SupervisorOptions), store, false, "", true)
	if err != nil || admitted == nil {
		t.Fatalf("external-only dispatch admission failed: client=%v err=%v", admitted, err)
	}
	t.Cleanup(func() {
		if closeErr := admitted.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	published, found, err := bindingrecord.Read(store.Root)
	if err != nil || !found {
		t.Fatalf("external-only admission did not publish a private owner: found=%t err=%v", found, err)
	}
	if published != admitted.Binding() {
		t.Fatalf("external-only admission published a different owner: got=%+v want=%+v", published, admitted.Binding())
	}
	complete, err := generationhistory.Complete(store.Root, published)
	if err != nil || !complete {
		t.Fatalf("external-only private owner is incomplete: complete=%t err=%v", complete, err)
	}
	assertExternalHandoffHead(t, store, legacy, published)
	probelog.RequireStarts(t, privateBase, 1)
	testfile.Require(t, externalLog, externalCalls)
}

func TestAdmissionHandoffRefusesPrivateInspectionMigration(t *testing.T) {
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	prepared, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	if err != nil || prepared == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", prepared, err)
	}
	privateBinding := prepared.Binding()
	if closeErr := prepared.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	legacy := privateBinding
	legacy.ConfigDigest = taskdigest.ComputeSHA256([]byte("private-legacy-config"))
	legacy.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("private-legacy-resolved-config"))
	legacy.Endpoint = "unix:" + filepath.Join(store.Root, ".supervisor", "run", "private-legacy.sock")
	historicalgroup.Open(t, store, legacy)

	admitted, err := supervisorsetup.PrepareAdmissionSupervisorContext(t.Context(), supervisorAdmissionSelection(Arguments{}, deps.withCapturedEnvironment()), supervisorAdmissionOptions(deps, deps.SupervisorOptions), store, false, "", true)
	if admitted != nil {
		t.Cleanup(func() {
			if closeErr := admitted.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	if err == nil {
		t.Fatal("private inspection migration was admitted automatically")
	}
	if errors.Is(err, supervisorgeneration.ErrExternalInspectionHandoffRequired) {
		t.Fatalf("private inspection migration took the external handoff path: %v", err)
	}
	head, migrated, readErr := inspectiongroup.ReadGroupHead(t.Context(), store)
	if readErr != nil || migrated || head.Supervisor != legacy {
		t.Fatalf("refused private migration changed the journal: head=%+v migrated=%t err=%v", head, migrated, readErr)
	}
}

func TestAdmissionHandoffConcurrentCallersElectOneOwner(t *testing.T) {
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	_, legacy, externalLog := newExternalInspectionHandoffFixture(t, store)
	externalCalls := testfile.Read(t, externalLog)

	clients := prepareSupervisorProbeAdmissions(t, store, deps, 16)
	for _, client := range clients {
		if client.Binding() != current.Binding() {
			t.Fatalf("concurrent handoff selected a different private owner: got=%+v want=%+v", client.Binding(), current.Binding())
		}
		if closeErr := client.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	assertExternalHandoffHead(t, store, legacy, current.Binding())
	testfile.Require(t, externalLog, externalCalls)
	probelog.RequireStarts(t, filepath.Dir(current.Binding().ConfigPath), 1)
}

func runExternalHandoffDispatchAdmission(t *testing.T, store *taskdir.Store, deps Dependencies, _ supervisorref.SupervisorRef) {
	t.Helper()
	admitted, err := supervisorsetup.PrepareAdmissionSupervisorContext(t.Context(), supervisorAdmissionSelection(Arguments{}, deps.withCapturedEnvironment()), supervisorAdmissionOptions(deps, deps.SupervisorOptions), store, false, "", true)
	if err != nil || admitted == nil {
		t.Fatalf("dispatch admission failed to hand off the external journal: client=%v err=%v", admitted, err)
	}
	t.Cleanup(func() {
		if closeErr := admitted.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
}

func runExternalHandoffModelsAdmission(t *testing.T, store *taskdir.Store, deps Dependencies, current supervisorref.SupervisorRef) {
	t.Helper()
	deps.RunnerExecutable = current.ClientExecutable
	_, admitted, _, err := prepareModelDiscoverySupervisor(Arguments{}, deps, store, providercandidate.ProfileCandidate{})
	if err != nil || admitted == nil {
		t.Fatalf("models admission failed to hand off the external journal: client=%v err=%v", admitted, err)
	}
	t.Cleanup(func() {
		if closeErr := admitted.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
}

func newAdmissionExternalHandoffFixture(t *testing.T) (*taskdir.Store, Dependencies, supervisorref.SupervisorRef, grouprecord.GroupRequestRecord, string, []byte, []byte) {
	t.Helper()
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	_, legacy, externalLog := newExternalInspectionHandoffFixture(t, store)
	requestPath := filepath.Join(store.Root, "inspection-group", "request.json")
	return store, deps, current.Binding(), legacy, externalLog, testfile.Read(t, externalLog), testfile.Read(t, requestPath)
}

func assertAdmissionExternalHandoff(t *testing.T, store *taskdir.Store, legacy grouprecord.GroupRequestRecord, current supervisorref.SupervisorRef, externalLog string, externalBefore, requestBefore []byte) {
	t.Helper()
	assertExternalHandoffHead(t, store, legacy, current)
	testfile.Require(t, externalLog, externalBefore)
	requestPath := filepath.Join(store.Root, "inspection-group", "request.json")
	testfile.Require(t, requestPath, requestBefore)
}

func TestAuthorizedUpgradeAdmissionDoesNotRecommendManualMigration(t *testing.T) {
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	supervisorfixturegeneration.WriteUpgradeDrain(t, store, current.Binding())
	authorizeAdmissionTestUpgrade(t, store, owner, deps.SupervisorOptions)
	journalPath := filepath.Join(store.Root, ".supervisor", "bootstrap.pending")
	journal := testfile.Read(t, journalPath)
	t.Cleanup(func() {
		testfile.Require(t, journalPath, journal)
		inspectiontasks.RequireNone(t, store)
	})

	cwd := supervisorfixturepaths.CanonicalTempDir(t)
	runner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, runner, "runner")
	deps.Catalog, deps.RunnerExecutable = modelfixture.Catalog(t, cwd, nil), runner
	deps.PrepareCandidate = providercandidate.ReadyCandidate(func(req taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		return inspectioncandidate.Profile(req, cwd, nil), nil
	})
	brief := filepath.Join(cwd, "brief.txt")
	testfile.Write(t, brief, []byte("This task must not be admitted."))
	for _, command := range []struct {
		name     string
		args     []string
		wantExit int
	}{
		{name: "dispatch", wantExit: 2, args: []string{"dispatch", "--provider", config.ProviderFixture, "--cwd", cwd, "--brief", brief, "--permission", "read-only", "--budget", "1m", "--root", store.Root}},
		{name: "models", wantExit: 1, args: modelfixture.Arguments(store.Root, cwd)},
	} {
		t.Run(command.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			var response controlresponse.Envelope
			exit := Run(append(command.args, "--json"), &stdout, &stderr, deps)
			if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
				t.Fatalf("exit=%d stdout=%s stderr=%s: %v", exit, &stdout, &stderr, err)
			}
			t.Logf("exit=%d failure=%+v task_record=%q", exit, response.Failure, response.TaskRecord)
			if exit != command.wantExit || response.Failure == nil || response.Failure.Code != "supervisor_setup_failed" || response.Failure.Stage != "start-supervisor" {
				t.Fatalf("command did not reach supervisor admission: %s", &stdout)
			}
			if command.name == "dispatch" && response.TaskRecord != "not_created" {
				t.Fatalf("upgrade refusal lost the dispatch creation outcome: %s", &stdout)
			}
			if response.Failure.NextAction != "stop_and_report" || response.Failure.RecoveryCommand != "" {
				t.Fatalf("retained installation upgrade recommended recovery outside the operation: %s", &stdout)
			}
		})
	}
}

func authorizeAdmissionTestUpgrade(t *testing.T, store *taskdir.Store, owner *componentfixture.Owner, options pueue.Options) {
	t.Helper()
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	op := upgradestate.UpgradeOperationID("upgrade-v1:" + strings.Repeat("9", 32))
	err = pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		authorizedOptions := componentfixture.PublicationOptions(t, store.Root, owner, options)
		authorizedOptions.PrivateMigrationAuthorizer = migrationqueue.Authorize
		if _, advanceErr := pueue.AdvancePrivateUpgradeDrainWithLock(ctx, pin, op, authorizedOptions); advanceErr != nil {
			return advanceErr
		}
		_, authorizeErr := pueue.AuthorizePrivateUpgradeCompletionWithLock(ctx, pin, op, authorizedOptions)
		return authorizeErr
	})
	if err != nil {
		t.Fatalf("authorize fixture upgrade: %v", err)
	}
	observation, found, err := upgradeview.Observe(t.Context(), pin, op)
	if err != nil || !found || observation.Phase != upgradestate.UpgradeAuthorized {
		t.Fatalf("fixture upgrade was not authorized: found=%t observation=%+v err=%v", found, observation, err)
	}
}

// An external inspection handoff completes only when the private generation
// is complete, which an unfinished legacy recovery alias forbids. The handoff
// refuses that alias before it starts a daemon, publishes a binding or
// prepares a routing edge.
func TestExternalInspectionHandoffRefusesAnUnfinishedRecoveryAliasBeforeStarting(t *testing.T) {
	store, deps, owner := newColdSupervisorProbeTestFixture(t)
	routed := withSupervisorProbeRouting(t, deps, owner)
	newExternalInspectionHandoffFixture(t, store)
	privateBase := filepath.Join(store.Root, ".supervisor")
	if err := os.MkdirAll(privateBase, 0o700); err != nil {
		t.Fatal(err)
	}
	// An orphan pending alias record: a legacy alias publication that stopped
	// before its alias was linked.
	if err := os.WriteFile(filepath.Join(privateBase, "legacy-supervisor.pending.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	refused := supervisorCommand(Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "migrate"}}}, routed)
	if waits := owner.DaemonWaits(); len(waits) != 0 {
		t.Fatalf("handoff over an unfinished alias started %d daemons", len(waits))
	}
	if _, found, err := bindingrecord.Read(store.Root); err != nil || found {
		t.Fatalf("handoff over an unfinished alias published a private binding: found=%t err=%v", found, err)
	}
	for _, name := range []string{"migration.json", "migration-complete.json"} {
		if _, err := os.Stat(filepath.Join(store.Root, "inspection-group", name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("handoff over an unfinished alias published %s: %v", name, err)
		}
	}
	if !errors.Is(refused.err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("handoff over an unfinished alias = code %d, %v; want a migration requirement", refused.code, refused.err)
	}
}

// Private admission over an external inspection head hands the routing
// journal over and then decides its gate again over the chain the handoff
// extended. A successor generation journal that already held a malformed
// completed edge, unreachable before the handoff, is first reached by that
// repeated gate, which refuses admission. Skipping it would admit over the
// malformed chain.
func TestPrivateAdmissionRepeatsItsGateOverTheChainItsHandoffExtended(t *testing.T) {
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	_, legacy, _ := newExternalInspectionHandoffFixture(t, store)
	journal, err := store.OpenInspectionGroupGenerationContext(t.Context(), grouprecord.GroupGeneration(current.Binding()), true)
	if err != nil {
		t.Fatal(err)
	}
	_, err = journal.Put("migration-complete.json", map[string]int{"schema_version": task.SchemaVersion})
	if err = errors.Join(err, journal.Close()); err != nil {
		t.Fatal(err)
	}
	before := len(owner.DaemonWaits())
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	admitted, err := supervisorprivateadmission.PreparePrivateAdmissionSupervisorContext(ctx, deps.supervisorLookup(), store, owner.SetupOptions(deps.SupervisorOptions))
	owner.OwnClient(admitted, err)
	owner.OwnDaemonClients(admitted, before)
	var fact *controlfact.ControlFactError
	if admitted != nil || !errors.As(err, &fact) || fact.Name != "migration-complete.json" {
		t.Fatalf("admission over a malformed extended chain = admitted %t, %v; want the malformed edge refused", admitted != nil, err)
	}
	// The refusal came after the handoff: its edge now leads the chain into
	// the generation whose journal holds the malformed edge.
	if _, _, readErr := inspectiongroup.ReadGroupHead(t.Context(), store); readErr == nil {
		t.Fatal("the handoff did not extend the chain to the malformed generation")
	}
	if seed, readErr := inspectiongroup.ReadGroupRequest(t.Context(), store); readErr != nil || seed != legacy {
		t.Fatalf("handoff rewrote the historical root: seed=%+v err=%v", seed, readErr)
	}
}

var errInjectedGroupHeadProof = errors.New("injected inspection group head proof failure")

// groupHeadProofFault fails the barrier that proves the root inspection
// group journal, which holds an unmigrated head's request.
type groupHeadProofFault struct {
	faultfixture.BaseFaultInjector
	dir string
}

func (f *groupHeadProofFault) OnDirBarrier(path string) error {
	if path == f.dir {
		return errInjectedGroupHeadProof
	}
	return nil
}

// headProofFailingRouting runs the manual migration over a store whose group
// head proof fails.
type headProofFailingRouting struct {
	*componentrouting.Route
	fault taskdir.FaultInjector
}

func (r headProofFailingRouting) MigrateOwn(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
	store.SetFaultInjector(r.fault)
	defer store.SetFaultInjector(nil)
	return r.Route.MigrateOwn(ctx, store, selected)
}

// A manual migration over an external inspection head starts a private
// supervisor and publishes its binding on that head, so it proves the head
// first: with the proof failing it reports uncertain durability and starts,
// binds and changes nothing; once the proof recovers it migrates.
func TestManualMigrationProvesTheExternalHeadBeforeStartingASupervisor(t *testing.T) {
	store, deps, owner := newColdSupervisorProbeTestFixture(t)
	routed := withSupervisorProbeRouting(t, deps, owner)
	routing, ok := routed.ownerRouting.(*componentrouting.Route)
	if !ok {
		t.Fatal("fixture routing is not the component preparation routing")
	}
	newExternalInspectionHandoffFixture(t, store)
	privateBase := filepath.Join(store.Root, ".supervisor")
	failing := routed
	failing.ownerRouting = headProofFailingRouting{Route: routing, fault: &groupHeadProofFault{dir: filepath.Join(store.Root, "inspection-group")}}

	refused := supervisorCommand(Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "migrate"}}}, failing)
	if waits := owner.DaemonWaits(); len(waits) != 0 {
		t.Fatalf("migration over an unproven head started %d daemons", len(waits))
	}
	if _, found, err := bindingrecord.Read(store.Root); err != nil || found {
		t.Fatalf("migration over an unproven head published a private binding: found=%t err=%v", found, err)
	}
	if _, err := os.Stat(filepath.Join(store.Root, "inspection-group-1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("migration over an unproven head prepared a successor journal: %v", err)
	}
	if !errors.Is(refused.err, prooferr.ErrUncertainDurability) || !errors.Is(refused.err, errInjectedGroupHeadProof) {
		t.Fatalf("migration over an unproven external head = code %d, %v; want the failed proof", refused.code, refused.err)
	}

	migrated := supervisorCommand(Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "migrate"}}}, routed)
	assertHandoffSupervisorResult(t, migrated, "migrated", "retry_dispatch")
	probelog.RequireStarts(t, privateBase, 1)
}
