package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/predecessor"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationguard"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rootstatus"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestUpgradePredecessorPublicPreconditionRefusalIsReadOnly(t *testing.T) {
	store, deps, client, _ := newOwnedSupervisorProbeTestFixture(t)
	supervisorfixturegeneration.WriteUpgradeDrain(t, store, client.Binding())
	before := rootstatus.Snapshot(t, store.Root)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", store.Root, "supervisor", "status", "--upgrade-predecessor", "upgrade-v1:" + strings.Repeat("9", 32), "--json"}, &stdout, &stderr, deps)
	response := historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
	observation := response.SupervisorControl.Upgrade.PredecessorObservation
	if code != 1 || observation == nil || observation.Stage != "precondition" || observation.State != "blocked" || response.SupervisorControl.NextAction != "stop_and_report" {
		t.Fatalf("precondition refusal changed: code=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	rootstatus.RequireUnchanged(t, store.Root, before)
}

// Setup uses only the existing public transition owners and a commit fault at
// the durable migrating link. It never writes a private journal map.
func upgradePredecessorAppFixture(t *testing.T, callbackRunner string) (*taskdir.Store, Dependencies, *componentfixture.Owner, string) {
	t.Helper()
	store, deps, original, owner := newOwnedSupervisorProbeTestFixture(t)
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	options := owner.SetupOptions(deps.SupervisorOptions)
	if callbackRunner != "" {
		options.PrivateTerminalEventRunner = callbackRunner
	}
	options.PrivateMigrationAuthorizer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error { return nil }
	options.DaemonWaitOwner = upgradePredecessorFixtureWaitOwner{owner: owner}
	stop := errors.New("fixture stops after canonical migrating link")
	var operation upgradestate.PrivateUpgradeObservation
	options.PrivateGenerationGuard = generationguard.Commit(func(ctx context.Context, root string, commit func() error) error {
		if guardErr := owner.GuardPrivateGenerationCommit(ctx, root, commit); guardErr != nil {
			return guardErr
		}
		current, found, readErr := upgradeview.Observe(ctx, pin, "")
		if readErr != nil {
			return readErr
		}
		if found && current.Phase == upgradestate.UpgradeMigrating {
			return stop
		}
		return nil
	})
	err = pueue.WithExistingBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		var setupErr error
		operation, setupErr = pueue.BeginPrivateUpgradeWithLock(ctx, pin, upgradestate.UpgradeOperationRequired, options)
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

type upgradePredecessorFixtureWaitOwner struct{ owner *componentfixture.Owner }

func (w upgradePredecessorFixtureWaitOwner) RegisterDaemonWait(root string, pid int, done <-chan struct{}) error {
	return w.owner.RegisterDaemonWait(root, pid, done)
}

func (upgradePredecessorFixtureWaitOwner) ObserveDaemonWait(context.Context, string, processidentity.ProcessRef) (bool, bool, error) {
	return false, false, errors.New("fixture prefix must never observe daemon closure")
}

func TestUpgradePredecessorCurrentPrefixIsReadOnly(t *testing.T) {
	store, deps, owner, op := upgradePredecessorAppFixture(t, "")
	alternate := filepath.Join(owner.Base(), "unselected-installation-client")
	deps.InitialSupervisorExecutable = alternate
	deps.SupervisorOptions.RuntimeClientExecutable = alternate
	// A file at the normal probe-directory path makes a filesystem probe fail.
	if err := os.Remove(filepath.Join(store.Root, ".probe")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.Root, ".probe"), []byte("metadata-only sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := rootstatus.Snapshot(t, store.Root)
	starts := len(owner.DaemonWaits())
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", store.Root, "supervisor", "status", "--upgrade-predecessor", op, "--json"}, &stdout, &stderr, deps)
	response := historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
	observation := response.SupervisorControl.Upgrade.PredecessorObservation
	if strings.Contains(stdout.String(), store.Root) || strings.Contains(stdout.String(), owner.Base()) {
		t.Fatal("public prefix response exposed private paths")
	}
	if code != 0 || observation.Stage != "completed" || observation.State != "observed" || observation.Cause != "" || observation.MaintenanceAssessment == nil || observation.MaintenanceAssessment.Readiness != "clear" {
		t.Fatalf("current prefix observation failed: observation=%+v err=%v", observation, stderr.String())
	}
	if response.SupervisorControl.NextAction != "stop_and_report" || response.SupervisorControl.MigrationReadiness != "unknown" {
		t.Fatal("prefix observation granted readiness")
	}
	rootstatus.RequireUpgradeUnchanged(t, store.Root, before)
	if len(owner.DaemonWaits()) != starts {
		t.Fatal("observer started a daemon")
	}
}

func TestUpgradePredecessorUnavailableDoesNotInventEmptyQueue(t *testing.T) {
	store, deps, owner, op := upgradePredecessorAppFixture(t, "")
	owner.RetireAll(t)
	if err := os.Remove(filepath.Join(store.Root, ".supervisor", "ready")); err != nil {
		t.Fatal(err)
	}
	before := rootstatus.Snapshot(t, store.Root)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", store.Root, "supervisor", "status", "--upgrade-predecessor", op, "--json"}, &stdout, &stderr, deps)
	response := historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
	observation := response.SupervisorControl.Upgrade.PredecessorObservation
	if code != 1 || observation.Stage != "predecessor_probe" || observation.State != "blocked" || observation.Cause != "predecessor_unavailable" || observation.MaintenanceAssessment != nil || observation.ProbeReason != pueue.PrivateSavedProbeEndpointAbsent {
		t.Fatalf("unavailable predecessor became empty queue: %+v err=%v", observation, stderr.String())
	}
	if response.RootID != store.RootID || response.SupervisorControl.Upgrade.OperationID != op || response.SupervisorControl.NextAction != "stop_and_report" {
		t.Fatal("probe reason lost exact attribution or Stop")
	}
	assertUpgradePredecessorProbeReasonPublic(t, stdout.String(), store.Root, owner.Base())
	rootstatus.RequireUpgradeUnchanged(t, store.Root, before)
}

func TestUpgradePredecessorQueueFaultNamesCurrentEdge(t *testing.T) {
	store, deps, _, op := upgradePredecessorAppFixture(t, "")
	var statuses atomic.Int32
	reject := filepath.Join(store.Root, ".supervisor", "reject-status")
	deps.SupervisorOptions.Observer = func(event queueprotocol.CommandEvent) {
		if event.Stage == "completed" && slices.Contains(event.Argv, "status") && statuses.Add(1) == 1 {
			if err := os.WriteFile(reject, nil, 0o600); err != nil {
				t.Error(err)
			}
		}
	}
	result := supervisorUpgradePredecessor(t.Context(), Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorUpgradePredecessor: op}}}, deps)
	observation := result.response.SupervisorControl.Upgrade.PredecessorObservation
	if result.code != 1 || observation.Stage != "queue_snapshot" || observation.State != "failed" || observation.Cause != "operational_fault" || observation.MaintenanceAssessment != nil {
		t.Fatalf("queue fault lost current edge: %+v err=%v", observation, result.err)
	}
}

func TestUpgradePredecessorChangedPairInvalidatesAssessment(t *testing.T) {
	store, deps, owner, op := upgradePredecessorAppFixture(t, "")
	daemon := filepath.Join(filepath.Dir(deps.InitialSupervisorExecutable), "pueued")
	removed := filepath.Join(owner.Base(), "held-fixture-daemon")
	var statuses atomic.Int32
	var moved atomic.Bool
	t.Cleanup(func() {
		if moved.Load() {
			if err := os.Rename(removed, daemon); err != nil {
				t.Error(err)
			}
		}
	})
	deps.SupervisorOptions.Observer = func(event queueprotocol.CommandEvent) {
		if event.Stage == "completed" && slices.Contains(event.Argv, "status") && statuses.Add(1) == 2 {
			if err := os.Rename(daemon, removed); err != nil {
				t.Error(err)
			} else {
				moved.Store(true)
			}
		}
	}
	result := supervisorUpgradePredecessor(t.Context(), Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorUpgradePredecessor: op}}}, deps)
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
	result := supervisorUpgradePredecessor(t.Context(), Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorUpgradePredecessor: op}}}, deps)
	observation := result.response.SupervisorControl.Upgrade.PredecessorObservation
	if result.code != 1 || observation.Stage != "maintenance_assessment" || observation.State != "failed" || observation.Cause != "operational_fault" || observation.MaintenanceAssessment == nil || observation.MaintenanceAssessment.FirstBlocker == nil || observation.MaintenanceAssessment.Readiness != "unknown" {
		t.Fatalf("broken root task became readiness: %+v err=%v", observation, result.err)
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
		result := supervisorUpgradePredecessor(ctx, Arguments{Values: commandinput.Values{Root: filepath.Join(t.TempDir(), "absent"), SupervisorOptions: commandinput.SupervisorOptions{SupervisorUpgradePredecessor: "upgrade-v1:" + strings.Repeat("a", 32)}}}, Dependencies{})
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
	original := testfile.Read(t, path)
	t.Cleanup(func() {
		if err := os.WriteFile(path, original, 0o600); err != nil {
			t.Error(err)
		}
	})
	var statuses atomic.Int32
	var changed atomic.Bool
	deps.SupervisorOptions.Observer = func(event queueprotocol.CommandEvent) {
		if event.Stage != "completed" || !slices.Contains(event.Argv, "status") || statuses.Add(1) != 2 {
			return
		}
		if changeErr := changeUpgradePredecessorIdentity(t, store, path, original, rootChange); changeErr != nil {
			t.Error(changeErr)
			return
		}
		changed.Store(true)
	}
	result := supervisorUpgradePredecessor(t.Context(), Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorUpgradePredecessor: op}}}, deps)
	observation := result.response.SupervisorControl.Upgrade.PredecessorObservation
	if !changed.Load() || result.code != 1 || observation.State != "failed" || observation.Cause != "subject_changed" || observation.MaintenanceAssessment != nil {
		t.Fatalf("changed identity retained attributed facts: %+v err=%v", observation, result.err)
	}
}

func changeUpgradePredecessorIdentity(t *testing.T, store *taskdir.Store, path string, original []byte, rootChange bool) error {
	t.Helper()
	if rootChange {
		var record rootrecord.RootRecord
		if err := controlrecord.DecodeStrict(original, &record); err != nil {
			return err
		}
		record.RootID = strings.Repeat("e", 32)
		data, err := controlrecord.MarshalCanonical(record)
		if err != nil {
			return err
		}
		return os.WriteFile(path, data, 0o600)
	}
	binding, found, err := bindingrecord.Read(store.Root)
	if err != nil || !found {
		return errors.Join(queueprotocol.ErrBinding, err)
	}
	supervisorfixturegeneration.WriteUpgradeDrain(t, store, binding)
	return nil
}

func TestUpgradePredecessorUnreadableContinuityDoesNotClaimIdentityDrift(t *testing.T) {
	store, deps, owner, op := upgradePredecessorAppFixture(t, "")
	record := filepath.Join(store.Root, "root.json")
	held := filepath.Join(owner.Base(), "held-root-record")
	var statuses atomic.Int32
	var moved atomic.Bool
	t.Cleanup(func() {
		if moved.Load() {
			if err := os.Rename(held, record); err != nil {
				t.Error(err)
			}
		}
	})
	deps.SupervisorOptions.Observer = func(event queueprotocol.CommandEvent) {
		if event.Stage == "completed" && slices.Contains(event.Argv, "status") && statuses.Add(1) == 2 {
			if err := os.Rename(record, held); err != nil {
				t.Error(err)
			} else {
				moved.Store(true)
			}
		}
	}
	result := supervisorUpgradePredecessor(t.Context(), Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorUpgradePredecessor: op}}}, deps)
	observation := result.response.SupervisorControl.Upgrade.PredecessorObservation
	if !moved.Load() || !errors.Is(result.err, os.ErrNotExist) {
		t.Fatalf("fixture did not create an unreadable root observation: moved=%t err=%v", moved.Load(), result.err)
	}
	if result.code != 1 || observation.State != "failed" || observation.Cause != "operational_fault" || observation.Stage == "completed" {
		t.Fatalf("unreadable continuity became proven identity drift: %+v err=%v", observation, result.err)
	}
	assertUpgradePredecessorAttributionCleared(t, observation)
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
	execfixture.WriteExecutable(t, runner, "runner")
	store, deps, owner, op := upgradePredecessorAppFixture(t, runner)
	assertUpgradeGenericPrimaryMismatch(t, store, deps, op)
	before := rootstatus.Snapshot(t, store.Root)
	starts := len(owner.DaemonWaits())
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", store.Root, "supervisor", "status", "--upgrade-predecessor", op, "--json"}, &stdout, &stderr, deps)
	response := historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
	observation := response.SupervisorControl.Upgrade.PredecessorObservation
	if code != 0 || observation.Stage != "completed" || observation.State != "observed" || observation.MaintenanceAssessment == nil {
		t.Fatalf("expected callback alias prefix unavailable: code=%d observation=%+v stderr=%s", code, observation, &stderr)
	}
	if !strings.Contains(stdout.String(), `"transport_source":"validated_predecessor_alias"`) {
		t.Fatalf("missing bounded alias provenance: %s", &stdout)
	}
	if response.SupervisorControl.NextAction != "stop_and_report" || response.SupervisorControl.MigrationReadiness != "unknown" || len(owner.DaemonWaits()) != starts {
		t.Fatal("alias observation changed readiness or started daemon")
	}
	rootstatus.RequireUpgradeUnchanged(t, store.Root, before)
}

func assertUpgradeGenericPrimaryMismatch(t *testing.T, store *taskdir.Store, deps Dependencies, op string) {
	t.Helper()
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	upgrade, found, err := upgradeview.Observe(t.Context(), pin, upgradestate.UpgradeOperationID(op))
	if err != nil || !found {
		t.Fatalf("missing canonical operation: %v", err)
	}
	primary := testfile.Read(t, supervisorroot.ConfigPath(store.Root))
	if taskdigest.ComputeSHA256(primary) == upgrade.Predecessor.ConfigDigest {
		t.Fatal("fixture did not commit actual callback rewrite")
	}
	var statuses atomic.Int32
	options := deps.SupervisorOptions
	options.Observer = func(event queueprotocol.CommandEvent) {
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

func assertUpgradePredecessorAttributionCleared(t *testing.T, observation *predecessor.Observation) {
	t.Helper()
	if observation.MaintenanceAssessment != nil || observation.ProbeReason != "" || observation.TransportSource != "" {
		t.Fatalf("invalidated observation retained attributed facts: %+v", observation)
	}
}

func TestUpgradePredecessorBindingFailureNamedThroughCLI(t *testing.T) {
	runner := filepath.Join(t.TempDir(), "delegate-run")
	execfixture.WriteExecutable(t, runner, "runner")
	store, deps, owner, op := upgradePredecessorAppFixture(t, runner)
	assertUpgradeGenericPrimaryMismatch(t, store, deps, op)
	// Fault only the fixture's canonical alias files (private_recovery.go names).
	// The primary callback rewrite and the migration journal remain untouched.
	for _, name := range []string{"legacy-pueue.yml", "legacy-supervisor.json"} {
		if err := os.Remove(filepath.Join(store.Root, ".supervisor", name)); err != nil {
			t.Fatal(err)
		}
	}
	before := rootstatus.Snapshot(t, store.Root)
	starts := len(owner.DaemonWaits())
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", store.Root, "supervisor", "status", "--upgrade-predecessor", op, "--json"}, &stdout, &stderr, deps)
	response := historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
	observation := response.SupervisorControl.Upgrade.PredecessorObservation
	if code != 1 || observation.Stage != predecessor.ProbeStage || observation.State != predecessor.Failed || observation.Cause != "binding_verification_failed" {
		t.Fatalf("binding failure was opaque: code=%d observation=%+v stderr=%s", code, observation, &stderr)
	}
	assertUpgradeBindingFailureProjection(t, response, store.Root, owner.Base())
	if len(owner.DaemonWaits()) != starts {
		t.Fatal("binding failure started daemon")
	}
	rootstatus.RequireUpgradeUnchanged(t, store.Root, before)
}

func assertUpgradeBindingFailureProjection(t *testing.T, response controlresponse.Envelope, privateValues ...string) {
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

type (
	upgradeBudgetTurn struct {
		command string
		release chan struct{}
	}
	upgradeBudgetGate struct {
		entered   chan upgradeBudgetTurn
		stop      chan struct{}
		once      sync.Once
		entries   atomic.Int32
		completed atomic.Int32
	}
)

func (g *upgradeBudgetGate) observe(event queueprotocol.CommandEvent) {
	command := ""
	if slices.Contains(event.Argv, "--version") {
		command = "version"
	} else if slices.Contains(event.Argv, "status") {
		command = "status"
	}
	if command == "" {
		return
	}
	if event.Stage == "completed" {
		g.completed.Add(1)
		return
	}
	if event.Stage != "entry" || g.entries.Add(1) > 3 {
		return
	}
	turn := upgradeBudgetTurn{command: command, release: make(chan struct{})}
	select {
	case g.entered <- turn:
	case <-g.stop:
		return
	}
	select {
	case <-turn.release:
	case <-g.stop:
	}
}
func (g *upgradeBudgetGate) open() { g.once.Do(func() { close(g.stop) }) }

type upgradeBudgetCall struct {
	result commandResult
	done   chan struct{}
}

func startUpgradeBudgetCall(t *testing.T, g *upgradeBudgetGate, run func() commandResult) *upgradeBudgetCall {
	t.Helper()
	call := &upgradeBudgetCall{done: make(chan struct{})}
	t.Cleanup(func() { g.open(); <-call.done })
	go func() { call.result = run(); close(call.done) }()
	return call
}

func awaitUpgradeBudgetTurn(t *testing.T, g *upgradeBudgetGate, call *upgradeBudgetCall) upgradeBudgetTurn {
	t.Helper()
	select {
	case turn := <-g.entered:
		return turn
	case <-call.done:
		t.Fatalf("observer ended before controlled command: %+v err=%v", call.result.response.SupervisorControl, call.result.err)
	case <-time.After(hanglimit.Duration):
		t.Fatal("observer never entered controlled command")
	}
	return upgradeBudgetTurn{}
}

func newUpgradeBudgetGate() *upgradeBudgetGate {
	return &upgradeBudgetGate{entered: make(chan upgradeBudgetTurn), stop: make(chan struct{})}
}

func TestUpgradePredecessorCompositeBudgetThroughCLI(t *testing.T) {
	runner := filepath.Join(t.TempDir(), "delegate-run")
	execfixture.WriteExecutable(t, runner, "runner")
	store, deps, owner, op := upgradePredecessorAppFixture(t, runner)
	deps = deps.withCapturedEnvironment()
	before := rootstatus.Snapshot(t, store.Root)
	starts := len(owner.DaemonWaits())
	synctest.Test(t, func(t *testing.T) {
		gate := newUpgradeBudgetGate()
		deps.SupervisorOptions.ObservationTimeout = time.Second
		deps.SupervisorOptions.Observer = gate.observe
		call := startUpgradeBudgetCall(t, gate, func() commandResult {
			var stdout, stderr bytes.Buffer
			code := Run([]string{"--root", store.Root, "supervisor", "status", "--upgrade-predecessor", op, "--json"}, &stdout, &stderr, deps)
			var response controlresponse.Envelope
			err := json.Unmarshal(stdout.Bytes(), &response)
			return commandResult{code: code, response: response, err: err}
		})
		for _, expected := range []string{"version", "status", "status"} {
			turn := awaitUpgradeBudgetTurn(t, gate, call)
			if turn.command != expected {
				t.Fatalf("command=%s want=%s", turn.command, expected)
			}
			// Fake time advances only while this owned command is held at entry.
			// Each .4s step fits the 1s command cap; the sequence consumes 1.2s.
			time.Sleep(400 * time.Millisecond)
			close(turn.release)
		}
		<-call.done
		observation := call.result.response.SupervisorControl.Upgrade.PredecessorObservation
		if call.result.err != nil || call.result.code != 0 || observation.Stage != predecessor.CompletedStage || observation.MaintenanceAssessment == nil || observation.MaintenanceAssessment.Readiness != "clear" {
			t.Fatalf("composite observation spent one command cap: result=%+v observation=%+v err=%v", call.result.response.SupervisorControl, observation, call.result.err)
		}
		if gate.entries.Load() != 3 || gate.completed.Load() != 3 || call.result.response.SupervisorControl.NextAction != "stop_and_report" {
			t.Fatal("composite observation changed command count or Stop")
		}
	})
	if len(owner.DaemonWaits()) != starts {
		t.Fatal("budget change started a daemon")
	}
	rootstatus.RequireUpgradeUnchanged(t, store.Root, before)
}

func TestUpgradePredecessorEarlierParentAndChildCapRemainAuthoritative(t *testing.T) {
	for _, earlier := range []bool{false, true} {
		t.Run(map[bool]string{false: "command_cap", true: "parent_deadline"}[earlier], func(t *testing.T) {
			testUpgradePredecessorBound(t, earlier)
		})
	}
}

func testUpgradePredecessorBound(t *testing.T, earlier bool) {
	runner := filepath.Join(t.TempDir(), "delegate-run")
	execfixture.WriteExecutable(t, runner, "runner")
	store, deps, owner, op := upgradePredecessorAppFixture(t, runner)
	before := rootstatus.Snapshot(t, store.Root)
	starts := len(owner.DaemonWaits())
	synctest.Test(t, func(t *testing.T) {
		gate := newUpgradeBudgetGate()
		deps.SupervisorOptions.ObservationTimeout = time.Second
		deps.SupervisorOptions.Observer = gate.observe
		parent := t.Context()
		cancel := func() {}
		hold := 1200 * time.Millisecond
		if earlier {
			parent, cancel = context.WithTimeout(parent, 200*time.Millisecond)
			hold = 400 * time.Millisecond
		}
		defer cancel()
		call := startUpgradeBudgetCall(t, gate, func() commandResult {
			return supervisorUpgradePredecessor(parent, Arguments{Values: commandinput.Values{Root: store.Root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorUpgradePredecessor: op}}}, deps)
		})
		turn := awaitUpgradeBudgetTurn(t, gate, call)
		if turn.command != "version" {
			t.Fatal("fixture did not enter owned constructor")
		}
		time.Sleep(hold)
		select {
		case <-call.done:
			t.Fatal("observer returned before admitted command joined")
		default:
		}
		close(turn.release)
		<-call.done
		want := queueprotocol.ErrInFlight
		if earlier {
			want = context.DeadlineExceeded
		}
		if call.result.code != 1 || !errors.Is(call.result.err, want) {
			t.Fatalf("lost owning bound %v: code=%d err=%v", want, call.result.code, call.result.err)
		}
		observation := call.result.response.SupervisorControl.Upgrade.PredecessorObservation
		if observation.TransportSource != "" || observation.ProbeReason != "" || observation.MaintenanceAssessment != nil || gate.completed.Load() != 1 {
			t.Fatalf("failed owned command leaked facts or failed join: %+v completed=%d", observation, gate.completed.Load())
		}
	})
	if len(owner.DaemonWaits()) != starts {
		t.Fatal("bounded failure started daemon")
	}
	rootstatus.RequireUpgradeUnchanged(t, store.Root, before)
}
