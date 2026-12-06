package app

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor"
	supervisorfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestUpgradePredecessorPublicPreconditionRefusalIsReadOnly(t *testing.T) {
	store, deps, client, _ := newOwnedSupervisorProbeTestFixture(t)
	supervisorfixture.WriteUpgradeDrain(t, store, client.Binding())
	before := snapshotMaintenanceStatusRoot(t, store.Root)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", store.Root, "supervisor", "status", "--upgrade-predecessor", "upgrade-v1:" + strings.Repeat("9", 32), "--json"}, &stdout, &stderr, deps)
	response := decodeHistoricalResponse(t, stdout.Bytes(), stderr.Bytes(), code)
	observation := response.SupervisorControl.Upgrade.PredecessorObservation
	if code != 1 || observation == nil || observation.Stage != "precondition" || observation.State != "blocked" || response.SupervisorControl.NextAction != "stop_and_report" {
		t.Fatalf("precondition refusal changed: code=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	assertMaintenanceStatusRootUnchanged(t, store.Root, before)
}

// Setup uses only the existing public transition owners and a commit fault at
// the durable migrating link. It never writes a private journal map.
func upgradePredecessorAppFixture(t *testing.T, callbackRunner string) (*taskdir.Store, Dependencies, *componentSupervisorFixture, string) {
	t.Helper()
	store, deps, original, owner := newOwnedSupervisorProbeTestFixture(t)
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	options := owner.setupOptions(deps.SupervisorOptions)
	if callbackRunner != "" {
		options.PrivateTerminalEventRunner = callbackRunner
	}
	options.PrivateMigrationAuthorizer = func(context.Context, string, task.SupervisorRef, []pueue.Job) error { return nil }
	options.DaemonWaitOwner = upgradePredecessorFixtureWaitOwner{owner: owner}
	stop := errors.New("fixture stops after canonical migrating link")
	var operation pueue.PrivateUpgradeObservation
	options.PrivateGenerationGuard = componentGenerationGuard(func(ctx context.Context, root string, commit func() error) error {
		if guardErr := owner.GuardPrivateGenerationCommit(ctx, root, commit); guardErr != nil {
			return guardErr
		}
		current, found, readErr := pueue.ObservePrivateUpgrade(ctx, pin, "")
		if readErr != nil {
			return readErr
		}
		if found && current.Phase == pueue.UpgradeMigrating {
			return stop
		}
		return nil
	})
	err = pueue.WithExistingBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		var setupErr error
		operation, setupErr = pueue.BeginPrivateUpgradeWithLock(ctx, pin, pueue.UpgradeOperationRequired, options)
		if setupErr != nil {
			return setupErr
		}
		if _, setupErr = pueue.AdvancePrivateUpgradeDrainWithLock(ctx, pin, operation.OperationID, options); setupErr != nil {
			return setupErr
		}
		if _, setupErr = pueue.AuthorizePrivateUpgradeCompletionWithLock(ctx, pin, operation.OperationID, options); setupErr != nil {
			return setupErr
		}
		target, _, completeErr := pueue.CompletePrivateUpgradeWithLock(ctx, pin, operation.OperationID, func(context.Context) (string, string, error) {
			return original.Binding().ClientExecutable, original.Binding().DaemonExecutable, nil
		}, options)
		if target != nil {
			completeErr = errors.Join(completeErr, target.CloseAfterPending(completeErr))
		}
		return completeErr
	})
	if !errors.Is(err, stop) {
		t.Fatalf("setup did not stop at canonical link: %v", err)
	}
	return store, deps, owner, string(operation.OperationID)
}

type upgradePredecessorFixtureWaitOwner struct{ owner *componentSupervisorFixture }

func (w upgradePredecessorFixtureWaitOwner) RegisterDaemonWait(root string, pid int, done <-chan struct{}) error {
	return w.owner.RegisterDaemonWait(root, pid, done)
}

func (upgradePredecessorFixtureWaitOwner) ObserveDaemonWait(context.Context, string, lifetime.ProcessRef) (bool, bool, error) {
	return false, false, errors.New("fixture prefix must never observe daemon closure")
}

func TestUpgradePredecessorCurrentPrefixIsReadOnly(t *testing.T) {
	store, deps, owner, op := upgradePredecessorAppFixture(t, "")
	alternate := filepath.Join(owner.base, "unselected-installation-client")
	deps.InitialSupervisorExecutable = alternate
	deps.SupervisorOptions.RuntimeClientExecutable = alternate
	// A file at the normal probe-directory path makes a filesystem probe fail.
	if err := os.Remove(filepath.Join(store.Root, ".probe")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.Root, ".probe"), []byte("metadata-only sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := snapshotMaintenanceStatusRoot(t, store.Root)
	starts := len(owner.daemonWaits())
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", store.Root, "supervisor", "status", "--upgrade-predecessor", op, "--json"}, &stdout, &stderr, deps)
	response := decodeHistoricalResponse(t, stdout.Bytes(), stderr.Bytes(), code)
	observation := response.SupervisorControl.Upgrade.PredecessorObservation
	if strings.Contains(stdout.String(), store.Root) || strings.Contains(stdout.String(), owner.base) {
		t.Fatal("public prefix response exposed private paths")
	}
	if code != 0 || observation.Stage != "completed" || observation.State != "observed" || observation.Cause != "" || observation.MaintenanceAssessment == nil || observation.MaintenanceAssessment.Readiness != "clear" {
		t.Fatalf("current prefix observation failed: observation=%+v err=%v", observation, stderr.String())
	}
	if response.SupervisorControl.NextAction != "stop_and_report" || response.SupervisorControl.MigrationReadiness != "unknown" {
		t.Fatal("prefix observation granted readiness")
	}
	assertUpgradePredecessorRecordsUnchanged(t, store.Root, before)
	if len(owner.daemonWaits()) != starts {
		t.Fatal("observer started a daemon")
	}
}

func assertUpgradePredecessorRecordsUnchanged(t *testing.T, root string, before maintenanceStatusSnapshot) {
	t.Helper()
	after := snapshotMaintenanceStatusRoot(t, root)
	// The fixture CLI logs its read-only status commands; canonical data and
	// every other root entry, including probe and recovery publications, must match.
	delete(before.files, filepath.Join(root, ".supervisor", "status"))
	delete(after.files, filepath.Join(root, ".supervisor", "status"))
	if !maps.Equal(before.files, after.files) || len(before.sockets) != len(after.sockets) {
		t.Fatal("prefix observer changed canonical records or created root entries")
	}
	for path, prior := range before.sockets {
		if current, found := after.sockets[path]; !found || !os.SameFile(prior, current) {
			t.Fatal("prefix observer changed endpoint")
		}
	}
}

func TestUpgradePredecessorDispositionPreservesIndependentFaults(t *testing.T) {
	for _, test := range []struct {
		cause  error
		state  SupervisorUpgradePredecessorState
		reason SupervisorUpgradePredecessorCause
	}{
		{nil, "observed", ""},
		{pueue.ErrBinding, "failed", "operational_fault"},
		{context.Canceled, "failed", "cancelled"},
		{context.DeadlineExceeded, "failed", "deadline_exceeded"},
		{errUpgradePredecessorUnavailable, "blocked", "predecessor_unavailable"},
		{errUpgradePredecessorSubjectChanged, "failed", "subject_changed"},
		{pueue.ErrPrivateSupervisorMigrationBusy, "blocked", ""},
		{errors.Join(pueue.ErrPrivateSupervisorMigrationBusy, os.ErrPermission), "failed", "operational_fault"},
		{errors.Join(context.DeadlineExceeded, os.ErrPermission), "failed", "operational_fault"},
	} {
		state, reason := upgradePredecessorDisposition(test.cause)
		if state != test.state || reason != test.reason {
			t.Fatalf("cause %v disposition=%s/%s want=%s/%s", test.cause, state, reason, test.state, test.reason)
		}
	}
	assessment := supervisor.MaintenanceAssessment{Readiness: "unknown"}
	state, reason := upgradePredecessorDisposition(&supervisor.MaintenanceError{Assessment: assessment, Cause: errors.Join(pueue.ErrPrivateSupervisorMigrationBusy, os.ErrPermission)})
	if state != "failed" || reason != "operational_fault" {
		t.Fatal("maintenance wrapper hid independent fault")
	}
}

func TestUpgradePredecessorUnavailableDoesNotInventEmptyQueue(t *testing.T) {
	store, deps, owner, op := upgradePredecessorAppFixture(t, "")
	for _, endpoint := range owner.endpoints {
		if err := endpoint.listener.Close(); err != nil {
			t.Fatal(err)
		}
		<-endpoint.done
	}
	if err := os.Remove(filepath.Join(store.Root, ".supervisor", "ready")); err != nil {
		t.Fatal(err)
	}
	before := snapshotMaintenanceStatusRoot(t, store.Root)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", store.Root, "supervisor", "status", "--upgrade-predecessor", op, "--json"}, &stdout, &stderr, deps)
	response := decodeHistoricalResponse(t, stdout.Bytes(), stderr.Bytes(), code)
	observation := response.SupervisorControl.Upgrade.PredecessorObservation
	if code != 1 || observation.Stage != "predecessor_probe" || observation.State != "blocked" || observation.Cause != "predecessor_unavailable" || observation.MaintenanceAssessment != nil || observation.ProbeReason != pueue.PrivateSavedProbeEndpointAbsent {
		t.Fatalf("unavailable predecessor became empty queue: %+v err=%v", observation, stderr.String())
	}
	if response.RootID != store.RootID || response.SupervisorControl.Upgrade.OperationID != op || response.SupervisorControl.NextAction != "stop_and_report" {
		t.Fatal("probe reason lost exact attribution or Stop")
	}
	assertUpgradePredecessorProbeReasonPublic(t, stdout.String(), store.Root, owner.base)
	assertUpgradePredecessorRecordsUnchanged(t, store.Root, before)
}

func TestUpgradePredecessorQueueFaultNamesCurrentEdge(t *testing.T) {
	store, deps, _, op := upgradePredecessorAppFixture(t, "")
	var statuses atomic.Int32
	reject := filepath.Join(store.Root, ".supervisor", "reject-status")
	deps.SupervisorOptions.Observer = func(event pueue.CommandEvent) {
		if event.Stage == "completed" && slices.Contains(event.Argv, "status") && statuses.Add(1) == 1 {
			if err := os.WriteFile(reject, nil, 0o600); err != nil {
				t.Error(err)
			}
		}
	}
	result := supervisorUpgradePredecessor(t.Context(), Arguments{Root: store.Root, SupervisorUpgradePredecessor: op}, deps)
	observation := result.response.SupervisorControl.Upgrade.PredecessorObservation
	if result.code != 1 || observation.Stage != "queue_snapshot" || observation.State != "failed" || observation.Cause != "operational_fault" || observation.MaintenanceAssessment != nil {
		t.Fatalf("queue fault lost current edge: %+v err=%v", observation, result.err)
	}
}

func TestUpgradePredecessorChangedPairInvalidatesAssessment(t *testing.T) {
	store, deps, owner, op := upgradePredecessorAppFixture(t, "")
	daemon := filepath.Join(filepath.Dir(deps.InitialSupervisorExecutable), "pueued")
	removed := filepath.Join(owner.base, "held-fixture-daemon")
	var statuses atomic.Int32
	var moved atomic.Bool
	t.Cleanup(func() {
		if moved.Load() {
			if err := os.Rename(removed, daemon); err != nil {
				t.Error(err)
			}
		}
	})
	deps.SupervisorOptions.Observer = func(event pueue.CommandEvent) {
		if event.Stage == "completed" && slices.Contains(event.Argv, "status") && statuses.Add(1) == 2 {
			if err := os.Rename(daemon, removed); err != nil {
				t.Error(err)
			} else {
				moved.Store(true)
			}
		}
	}
	result := supervisorUpgradePredecessor(t.Context(), Arguments{Root: store.Root, SupervisorUpgradePredecessor: op}, deps)
	observation := result.response.SupervisorControl.Upgrade.PredecessorObservation
	if !moved.Load() || result.code != 1 || observation.Cause != "subject_changed" || observation.Stage == "completed" || observation.State != "failed" {
		t.Fatalf("changed pair retained attributed assessment: %+v err=%v", observation, result.err)
	}
	assertUpgradePredecessorAttributionCleared(t, observation)
}

func TestUpgradePredecessorAssessmentFaultIsNotReadiness(t *testing.T) {
	store, deps, _, op := upgradePredecessorAppFixture(t, "")
	if err := os.MkdirAll(filepath.Join(store.Root, "tasks", strings.Repeat("a", 32)), 0o700); err != nil {
		t.Fatal(err)
	}
	result := supervisorUpgradePredecessor(t.Context(), Arguments{Root: store.Root, SupervisorUpgradePredecessor: op}, deps)
	observation := result.response.SupervisorControl.Upgrade.PredecessorObservation
	if result.code != 1 || observation.Stage != "maintenance_assessment" || observation.State != "failed" || observation.Cause != "operational_fault" || observation.MaintenanceAssessment == nil || observation.MaintenanceAssessment.FirstBlocker == nil || observation.MaintenanceAssessment.Readiness != "unknown" {
		t.Fatalf("broken root task became readiness: %+v err=%v", observation, result.err)
	}
}

func TestUpgradePredecessorFailuresDiscardAttributedAssessment(t *testing.T) {
	for _, cause := range []error{errUpgradePredecessorSubjectChanged, errors.Join(context.Canceled, errUpgradePredecessorCleanup), errors.Join(pueue.ErrPrivateSupervisorMigrationBusy, errUpgradePredecessorCleanup)} {
		response := newSupervisorCommandResponse("status")
		observation := &SupervisorUpgradePredecessorObservation{Stage: upgradePredecessorAssessmentStage, MaintenanceAssessment: &SupervisorUpgradePredecessorAssessment{Readiness: "clear", ActiveWork: "none"}}
		response.SupervisorControl.Upgrade = &SupervisorUpgradeResponse{PredecessorObservation: observation}
		result := finishUpgradePredecessorObservation(response, observation, cause)
		if result.code != 1 || observation.State != "failed" || observation.Stage == "completed" || observation.MaintenanceAssessment != nil || !errors.Is(result.err, cause) {
			t.Fatalf("fault retained assessment or lost cause: %+v err=%v", observation, result.err)
		}
	}
}

func TestUpgradePredecessorContextFailureNamesPrecondition(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		if deadline {
			cancel()
			var expired context.CancelFunc
			ctx, expired = context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
			defer expired()
		} else {
			cancel()
		}
		result := supervisorUpgradePredecessor(ctx, Arguments{Root: filepath.Join(t.TempDir(), "absent"), SupervisorUpgradePredecessor: "upgrade-v1:" + strings.Repeat("a", 32)}, Dependencies{})
		observation := result.response.SupervisorControl.Upgrade.PredecessorObservation
		want := "cancelled"
		if deadline {
			want = "deadline_exceeded"
		}
		if result.code != 1 || string(observation.Cause) != want || observation.Stage != "precondition" || observation.MaintenanceAssessment != nil {
			t.Fatalf("context cause lost: %+v err=%v", observation, result.err)
		}
	}
}

func TestUpgradePredecessorChangedRootOrOperationInvalidatesAssessment(t *testing.T) {
	for _, rootChange := range []bool{false, true} {
		t.Run(map[bool]string{false: "operation", true: "root"}[rootChange], func(t *testing.T) { testUpgradePredecessorIdentityChange(t, rootChange) })
	}
}

func testUpgradePredecessorIdentityChange(t *testing.T, rootChange bool) {
	t.Helper()
	store, deps, _, op := upgradePredecessorAppFixture(t, "")
	path := filepath.Join(store.Root, ".supervisor", "bootstrap.pending")
	if rootChange {
		path = filepath.Join(store.Root, "root.json")
	}
	original := readSupervisorProbeTestFile(t, path)
	t.Cleanup(func() {
		if err := os.WriteFile(path, original, 0o600); err != nil {
			t.Error(err)
		}
	})
	var statuses atomic.Int32
	var changed atomic.Bool
	deps.SupervisorOptions.Observer = func(event pueue.CommandEvent) {
		if event.Stage != "completed" || !slices.Contains(event.Argv, "status") || statuses.Add(1) != 2 {
			return
		}
		if changeErr := changeUpgradePredecessorIdentity(t, store, path, original, rootChange); changeErr != nil {
			t.Error(changeErr)
			return
		}
		changed.Store(true)
	}
	result := supervisorUpgradePredecessor(t.Context(), Arguments{Root: store.Root, SupervisorUpgradePredecessor: op}, deps)
	observation := result.response.SupervisorControl.Upgrade.PredecessorObservation
	if !changed.Load() || result.code != 1 || observation.State != "failed" || observation.Cause != "subject_changed" || observation.MaintenanceAssessment != nil {
		t.Fatalf("changed identity retained attributed facts: %+v err=%v", observation, result.err)
	}
}

func changeUpgradePredecessorIdentity(t *testing.T, store *taskdir.Store, path string, original []byte, rootChange bool) error {
	t.Helper()
	if rootChange {
		var record task.RootRecord
		if err := task.DecodeStrict(original, &record); err != nil {
			return err
		}
		record.RootID = strings.Repeat("e", 32)
		data, err := task.MarshalCanonical(record)
		if err != nil {
			return err
		}
		return os.WriteFile(path, data, 0o600)
	}
	binding, found, err := pueue.ReadPrivateSupervisorBinding(store.Root)
	if err != nil || !found {
		return errors.Join(pueue.ErrBinding, err)
	}
	supervisorfixture.WriteUpgradeDrain(t, store, binding)
	return nil
}

func TestUpgradePredecessorUnreadableContinuityDoesNotClaimIdentityDrift(t *testing.T) {
	store, deps, owner, op := upgradePredecessorAppFixture(t, "")
	record := filepath.Join(store.Root, "root.json")
	held := filepath.Join(owner.base, "held-root-record")
	var statuses atomic.Int32
	var moved atomic.Bool
	t.Cleanup(func() {
		if moved.Load() {
			if err := os.Rename(held, record); err != nil {
				t.Error(err)
			}
		}
	})
	deps.SupervisorOptions.Observer = func(event pueue.CommandEvent) {
		if event.Stage == "completed" && slices.Contains(event.Argv, "status") && statuses.Add(1) == 2 {
			if err := os.Rename(record, held); err != nil {
				t.Error(err)
			} else {
				moved.Store(true)
			}
		}
	}
	result := supervisorUpgradePredecessor(t.Context(), Arguments{Root: store.Root, SupervisorUpgradePredecessor: op}, deps)
	observation := result.response.SupervisorControl.Upgrade.PredecessorObservation
	if !moved.Load() || !errors.Is(result.err, os.ErrNotExist) {
		t.Fatalf("fixture did not create an unreadable root observation: moved=%t err=%v", moved.Load(), result.err)
	}
	if result.code != 1 || observation.State != "failed" || observation.Cause != "operational_fault" || observation.Stage == "completed" {
		t.Fatalf("unreadable continuity became proven identity drift: %+v err=%v", observation, result.err)
	}
	assertUpgradePredecessorAttributionCleared(t, observation)
}

func TestUpgradePredecessorContinuityKeepsUnknownDistinctFromDrift(t *testing.T) {
	before := pueue.PrivateUpgradePredecessorSubject{}
	after := before
	after.Diagnostic.Fault = "root_unverified"
	for _, test := range []struct {
		name  string
		cause error
		want  SupervisorUpgradePredecessorCause
	}{
		{"permission", os.ErrPermission, "operational_fault"},
		{"identity with independent read fault", errors.Join(task.ErrIdentityMismatch, os.ErrPermission), "operational_fault"},
		{"cancelled read", context.Canceled, "cancelled"},
		{"expired read", context.DeadlineExceeded, "deadline_exceeded"},
		{"proven identity", task.ErrIdentityMismatch, "subject_changed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cause := upgradePredecessorContinuityError(before, after, test.cause)
			_, reason := upgradePredecessorDisposition(cause)
			if reason != test.want || !errors.Is(cause, test.cause) {
				t.Fatalf("continuity cause changed: got=%s want=%s cause=%v", reason, test.want, cause)
			}
		})
	}
	after.Diagnostic.Fault = "operation_changed"
	cause := upgradePredecessorContinuityError(before, after, pueue.ErrPrivateUpgradeOperation)
	if !errors.Is(cause, errUpgradePredecessorSubjectChanged) || !errors.Is(cause, pueue.ErrPrivateUpgradeOperation) {
		t.Fatalf("explicit OP drift lost its proof: %v", cause)
	}
	after = before
	after.ClientExecutable = "different-retained-pair"
	if cause := upgradePredecessorContinuityError(before, after, nil); !errors.Is(cause, errUpgradePredecessorSubjectChanged) {
		t.Fatalf("successful unequal snapshot lost drift: %v", cause)
	}
}

func TestUpgradePredecessorProbeReasonRequiresPureUnavailable(t *testing.T) {
	for _, test := range []struct {
		cause error
		keep  bool
	}{
		{nil, false},
		{errUpgradePredecessorUnavailable, true},
		{errors.Join(errUpgradePredecessorUnavailable, errUpgradePredecessorSubjectChanged), false},
		{errors.Join(errUpgradePredecessorUnavailable, os.ErrPermission), false},
		{errors.Join(errUpgradePredecessorUnavailable, errUpgradePredecessorCleanup), false},
		{errors.Join(errUpgradePredecessorUnavailable, context.Canceled), false},
		{errors.Join(errUpgradePredecessorUnavailable, context.DeadlineExceeded), false},
	} {
		response := newSupervisorCommandResponse("status")
		observation := &SupervisorUpgradePredecessorObservation{Stage: upgradePredecessorProbeStage, ProbeReason: pueue.PrivateSavedProbeEndpointAbsent, TransportSource: pueue.PrivateUpgradePredecessorValidatedAlias}
		response.SupervisorControl.Upgrade = &SupervisorUpgradeResponse{PredecessorObservation: observation}
		result := finishUpgradePredecessorObservation(response, observation, test.cause)
		want := pueue.PrivateSavedProbeNotReadyReason("")
		if test.keep {
			want = pueue.PrivateSavedProbeEndpointAbsent
		}
		wantSource := pueue.PrivateUpgradePredecessorTransportSource("")
		if test.cause == nil || test.keep {
			wantSource = pueue.PrivateUpgradePredecessorValidatedAlias
		}
		if observation.TransportSource != wantSource || observation.ProbeReason != want || (test.cause != nil && !errors.Is(result.err, test.cause)) {
			t.Fatalf("probe reason attribution changed: reason=%q cause=%v err=%v", observation.ProbeReason, test.cause, result.err)
		}
	}
}

func assertUpgradePredecessorProbeReasonPublic(t *testing.T, data string, privateValues ...string) {
	t.Helper()
	if !strings.Contains(data, `"probe_reason":"endpoint_absent"`) {
		t.Fatalf("public reason disappeared: %s", data)
	}
	for _, private := range privateValues {
		if strings.Contains(data, private) {
			t.Fatalf("public reason leaked private data: %s", data)
		}
	}
}

func TestUpgradePredecessorCallbackTransitionFollowsCanonicalAlias(t *testing.T) {
	runner := filepath.Join(t.TempDir(), "delegate-run")
	writeRunnerFixture(t, runner, "runner")
	store, deps, owner, op := upgradePredecessorAppFixture(t, runner)
	assertUpgradeGenericPrimaryMismatch(t, store, deps, op)
	before := snapshotMaintenanceStatusRoot(t, store.Root)
	starts := len(owner.daemonWaits())
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", store.Root, "supervisor", "status", "--upgrade-predecessor", op, "--json"}, &stdout, &stderr, deps)
	response := decodeHistoricalResponse(t, stdout.Bytes(), stderr.Bytes(), code)
	observation := response.SupervisorControl.Upgrade.PredecessorObservation
	if code != 0 || observation.Stage != "completed" || observation.State != "observed" || observation.MaintenanceAssessment == nil {
		t.Fatalf("expected callback alias prefix unavailable: code=%d observation=%+v stderr=%s", code, observation, &stderr)
	}
	if !strings.Contains(stdout.String(), `"transport_source":"validated_predecessor_alias"`) {
		t.Fatalf("missing bounded alias provenance: %s", &stdout)
	}
	if response.SupervisorControl.NextAction != "stop_and_report" || response.SupervisorControl.MigrationReadiness != "unknown" || len(owner.daemonWaits()) != starts {
		t.Fatal("alias observation changed readiness or started daemon")
	}
	assertUpgradePredecessorRecordsUnchanged(t, store.Root, before)
}

func assertUpgradeGenericPrimaryMismatch(t *testing.T, store *taskdir.Store, deps Dependencies, op string) {
	t.Helper()
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	upgrade, found, err := pueue.ObservePrivateUpgrade(t.Context(), pin, pueue.UpgradeOperationID(op))
	if err != nil || !found {
		t.Fatalf("missing canonical operation: %v", err)
	}
	primary := readSupervisorProbeTestFile(t, pueue.PrivateConfigPath(store.Root))
	if task.ComputeSHA256(primary) == upgrade.Predecessor.ConfigDigest {
		t.Fatal("fixture did not commit actual callback rewrite")
	}
	var statuses atomic.Int32
	options := deps.SupervisorOptions
	options.Observer = func(event pueue.CommandEvent) {
		if event.Stage == "entry" && slices.Contains(event.Argv, "status") {
			statuses.Add(1)
		}
	}
	err = pueue.WithExistingBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		client, reason, probeErr := pueue.ObserveSavedPrivateMaintenanceWithLock(ctx, store.Root, upgrade.Predecessor, options, nil)
		if client != nil {
			probeErr = errors.Join(probeErr, client.CloseAfterPending(probeErr))
		}
		if probeErr != nil || client != nil || reason != pueue.PrivateSavedProbeConfigBindingChanged {
			t.Fatalf("generic S5 contract changed: reason=%q client=%t err=%v", reason, client != nil, probeErr)
		}
		return probeErr
	})
	if err != nil || statuses.Load() != 0 {
		t.Fatalf("generic primary mismatch ran endpoint probe: statuses=%d err=%v", statuses.Load(), err)
	}
}

func assertUpgradePredecessorAttributionCleared(t *testing.T, observation *SupervisorUpgradePredecessorObservation) {
	t.Helper()
	if observation.MaintenanceAssessment != nil || observation.ProbeReason != "" || observation.TransportSource != "" {
		t.Fatalf("invalidated observation retained attributed facts: %+v", observation)
	}
}

func TestUpgradePredecessorBindingRouteAttribution(t *testing.T) {
	for _, row := range []struct {
		stage SupervisorUpgradePredecessorStage
		cause error
		keep  bool
	}{
		{upgradePredecessorProbeStage, pueue.ErrBinding, true},
		{upgradePredecessorProbeStage, errors.Join(pueue.ErrBinding, pueue.ErrBinding), true},
		{upgradePredecessorQueueStage, pueue.ErrBinding, false},
		{upgradePredecessorAssessmentStage, pueue.ErrBinding, false},
		{upgradePredecessorProbeStage, errors.Join(pueue.ErrBinding, os.ErrPermission), false},
		{upgradePredecessorProbeStage, errors.Join(pueue.ErrBinding, context.Canceled), false},
		{upgradePredecessorProbeStage, errors.Join(pueue.ErrBinding, context.DeadlineExceeded), false},
		{upgradePredecessorProbeStage, errors.Join(pueue.ErrBinding, errUpgradePredecessorCleanup), false},
		{upgradePredecessorProbeStage, errors.Join(pueue.ErrBinding, errUpgradePredecessorSubjectChanged), false},
	} {
		response := newSupervisorCommandResponse("status")
		observation := &SupervisorUpgradePredecessorObservation{Stage: row.stage, TransportSource: pueue.PrivateUpgradePredecessorRecordedPrimary}
		response.SupervisorControl.Upgrade = &SupervisorUpgradeResponse{PredecessorObservation: observation}
		got := finishUpgradePredecessorObservation(response, observation, row.cause)
		want := pueue.PrivateUpgradePredecessorTransportSource("")
		if row.keep {
			want = pueue.PrivateUpgradePredecessorRecordedPrimary
		}
		if observation.TransportSource != want || observation.ProbeReason != "" || got.code != 1 || !errors.Is(got.err, row.cause) || got.response.SupervisorControl.NextAction != "stop_and_report" {
			t.Fatalf("binding route attribution changed: observation=%+v err=%v", observation, got.err)
		}
		if row.keep && observation.Cause != "binding_verification_failed" {
			t.Fatalf("binding failure became readiness: %+v", observation)
		}
	}
}

func TestUpgradePredecessorBindingFailureNamedThroughCLI(t *testing.T) {
	runner := filepath.Join(t.TempDir(), "delegate-run")
	writeRunnerFixture(t, runner, "runner")
	store, deps, owner, op := upgradePredecessorAppFixture(t, runner)
	assertUpgradeGenericPrimaryMismatch(t, store, deps, op)
	// Fault only the fixture's canonical alias files (private_recovery.go names).
	// The primary callback rewrite and the migration journal remain untouched.
	for _, name := range []string{"legacy-pueue.yml", "legacy-supervisor.json"} {
		if err := os.Remove(filepath.Join(store.Root, ".supervisor", name)); err != nil {
			t.Fatal(err)
		}
	}
	before := snapshotMaintenanceStatusRoot(t, store.Root)
	starts := len(owner.daemonWaits())
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", store.Root, "supervisor", "status", "--upgrade-predecessor", op, "--json"}, &stdout, &stderr, deps)
	response := decodeHistoricalResponse(t, stdout.Bytes(), stderr.Bytes(), code)
	observation := response.SupervisorControl.Upgrade.PredecessorObservation
	if code != 1 || observation.Stage != upgradePredecessorProbeStage || observation.State != upgradePredecessorFailed || observation.Cause != "binding_verification_failed" {
		t.Fatalf("binding failure was opaque: code=%d observation=%+v stderr=%s", code, observation, &stderr)
	}
	assertUpgradeBindingFailureProjection(t, response, store.Root, owner.base)
	if len(owner.daemonWaits()) != starts {
		t.Fatal("binding failure started daemon")
	}
	assertUpgradePredecessorRecordsUnchanged(t, store.Root, before)
}

func assertUpgradeBindingFailureProjection(t *testing.T, response Response, privateValues ...string) {
	t.Helper()
	observation := response.SupervisorControl.Upgrade.PredecessorObservation
	if observation.TransportSource != pueue.PrivateUpgradePredecessorRecordedPrimary || observation.ProbeReason != "" || observation.MaintenanceAssessment != nil || response.SupervisorControl.NextAction != "stop_and_report" || response.SupervisorControl.ReasonCode != "" {
		t.Fatalf("binding failure attribution changed: %+v", response.SupervisorControl)
	}
	if !strings.Contains(response.Error, "predecessor binding verification failed; preserve the exact operation") {
		t.Fatalf("binding failure human summary was opaque: %s", response.Error)
	}
	for _, private := range privateValues {
		if strings.Contains(response.Error, private) {
			t.Fatalf("binding summary leaked private data: %s", response.Error)
		}
	}
}
