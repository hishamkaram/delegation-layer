package pueue

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestPublishedPairReconcilesPathSplit(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "stopped"}[stopped], func(t *testing.T) {
			testPublishedPairPathSplit(t, stopped)
		})
	}
}

func TestPreparePrivateMigrationPinsPublishedResolver(t *testing.T) {
	fixture, original, _ := newPrivateReconciliationFixture(t)
	t.Chdir(testsupport.CanonicalTemp(t))
	var prepared *Client
	err := WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
		var prepareErr error
		prepared, prepareErr = PreparePrivateForMigrationWithLock(ctx, fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
		return prepareErr
	})
	if prepared != nil {
		t.Cleanup(func() {
			if closeErr := prepared.CloseAfterPending(err); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Binding() != original {
		t.Fatalf("caller cwd replaced published resolver: got=%+v want=%+v", prepared.Binding(), original)
	}
}

func testPublishedPairPathSplit(t *testing.T, stopped bool) {
	t.Helper()
	fixture, original, candidate := newPrivateReconciliationFixture(t)
	identity := migration.ForBinding(candidate)
	identityPath := identityrecord.DaemonPath(filepath.Dir(original.ConfigPath))
	fixturefiles.WriteRecord(t, identityPath, identity)
	before := fixturefiles.Read(t, identityPath)
	if stopped {
		if err := os.Remove(filepath.Join(filepath.Dir(original.ConfigPath), "ready")); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := reconcilePrivateTestPair(t, fixture, candidate); err != nil {
			t.Fatal(err)
		}
	}
	got, found, err := bindingrecord.Read(fixture.StateRoot)
	if err != nil || !found || got != candidate {
		t.Fatalf("binding not repaired: %+v found=%t err=%v", got, found, err)
	}
	if after := fixturefiles.Read(t, identityPath); !bytes.Equal(before, after) {
		t.Fatal("metadata reconciliation rewrote daemon provenance")
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestPublishedPairRefusesUnrecordedStoppedReplacement(t *testing.T) {
	fixture, original, candidate := newPrivateReconciliationFixture(t)
	for _, path := range []string{original.ClientExecutable, original.DaemonExecutable, filepath.Join(filepath.Dir(original.ConfigPath), "ready")} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	before := fixturefiles.Tree(t, fixture.StateRoot)
	for range 2 {
		err := reconcilePrivateTestPair(t, fixture, candidate)
		if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || privateRecoveryReason(err) != "predecessor_pair_unavailable" {
			t.Fatalf("unrecorded stopped replacement = %v, want predecessor_pair_unavailable", err)
		}
		if after := fixturefiles.Tree(t, fixture.StateRoot); !reflect.DeepEqual(before, after) {
			t.Fatal("unrecorded stopped replacement changed private state or daemon logs")
		}
		supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
	}
}

func TestPublishedHistoricalPairConflictRefusesBeforeSelection(t *testing.T) {
	fixture, published, candidate := newPrivateReconciliationFixture(t)
	published.ExecutableIdentity = ""
	published.ClientSHA256, published.DaemonSHA256 = strings.Repeat("a", 64), strings.Repeat("b", 64)
	fixturefiles.WriteRecord(t, identityrecord.BindingPath(fixture.StateRoot), identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: published})
	fixturefiles.WriteRecord(t, identityrecord.DaemonPath(filepath.Dir(published.ConfigPath)), migration.ForBinding(candidate))
	before := fixturefiles.Tree(t, fixture.StateRoot)
	selected := false
	err := WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
		_, err := ReconcilePublishedPrivatePairAttemptWithLock(ctx, fixture.StateRoot, func(context.Context) (string, string, error) {
			selected = true
			return candidate.ClientExecutable, candidate.DaemonExecutable, nil
		}, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}})
		return err
	})
	if !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || privateRecoveryReason(err) != "identity_conflict" || selected {
		t.Fatalf("historical conflict reached replacement selection: selected=%t err=%v", selected, err)
	}
	if after := fixturefiles.Tree(t, fixture.StateRoot); !reflect.DeepEqual(before, after) {
		t.Fatal("historical conflict changed private state or daemon logs")
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestSupervisorUpgradePreservesConflictingState(t *testing.T) {
	for _, fault := range []string{"live-missing-pair", "bootstrap", "history-predecessor", "history-successor"} {
		t.Run(fault, func(t *testing.T) {
			fixture, original, candidate := newPrivateReconciliationFixture(t)
			identity := migration.ForBinding(candidate)
			if fault == "live-missing-pair" {
				identity = migration.ForBinding(original)
				if err := os.Remove(original.ClientExecutable); err != nil {
					t.Fatal(err)
				}
			}
			identityPath := identityrecord.DaemonPath(filepath.Dir(original.ConfigPath))
			fixturefiles.WriteRecord(t, identityPath, identity)
			injectPrivateReconciliationFault(t, fixture, original, identity, fault)
			bindingBefore := fixturefiles.Read(t, identityrecord.BindingPath(fixture.StateRoot))
			identityBefore := fixturefiles.Read(t, identityPath)
			err := reconcilePrivateTestPair(t, fixture, candidate)
			if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
				t.Fatalf("unproven reconciliation accepted: %v", err)
			}
			fixturefiles.AssertUnchanged(t, identityrecord.BindingPath(fixture.StateRoot), bindingBefore, true)
			fixturefiles.AssertUnchanged(t, identityPath, identityBefore, true)
			supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
		})
	}
}

func injectPrivateReconciliationFault(t *testing.T, fixture supervisorfixture.Paths, original supervisorref.SupervisorRef, identity migration.DaemonIdentity, fault string) {
	t.Helper()
	switch fault {
	case "bootstrap":
		if err := markPrivateBootstrapPending(fixture.StateRoot); err != nil {
			t.Fatal(err)
		}
	case "history-predecessor", "history-successor":
		other := identity
		other.Executable += "-other"
		edge := migration.Record{SchemaVersion: task.SchemaVersion, Legacy: identity, Successor: other, LegacyPID: 123, LegacyStopped: true}
		if fault == "history-successor" {
			edge.Legacy, edge.Successor = other, identity
		}
		fixturefiles.WriteRecord(t, migrationhistory.Path(filepath.Dir(original.ConfigPath)), migration.History{SchemaVersion: task.SchemaVersion, Migrations: []migration.Record{edge}})
	}
}

func TestInspectionPreservesVerifiedPredecessor(t *testing.T) {
	fixture, original, candidate := newPrivateReconciliationFixture(t)
	if err := os.Remove(identityrecord.BindingPath(fixture.StateRoot)); err != nil {
		t.Fatal(err)
	}
	if err := PublishVerifiedPrivatePredecessorWithOptionsAndLock(t.Context(), fixture.StateRoot, candidate, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}}); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("unverified predecessor accepted: %v", err)
	}
	if err := PublishVerifiedPrivatePredecessorWithOptionsAndLock(t.Context(), fixture.StateRoot, original, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}}); err != nil {
		t.Fatal(err)
	}
	got, found, err := bindingrecord.Read(fixture.StateRoot)
	if err != nil || !found || got != original {
		t.Fatalf("actual predecessor not preserved: %+v found=%t err=%v", got, found, err)
	}
}

func newPrivateReconciliationFixture(t *testing.T) (supervisorfixture.Paths, supervisorref.SupervisorRef, supervisorref.SupervisorRef) {
	t.Helper()
	fixture := supervisorfixture.New(t)
	const readyCommand = `touch "$(dirname "$config")/ready"`
	beforeReady, afterReady, found := strings.Cut(supervisorfixture.Daemon, readyCommand)
	if !found {
		t.Fatal("daemon fixture readiness command missing")
	}
	// Install publication faults before the client can observe readiness.
	daemonSource := beforeReady + `
if [ -f "$(dirname "$config")/block-identity-publication" ]; then
  mkdir "$(dirname "$config")/identity.pending.json"
fi
if [ -f "$(dirname "$config")/block-daemon-publication" ]; then
  mv "$(dirname "$config")/daemon.identity.json" "$(dirname "$config")/daemon.identity.before-fault.json"
  mkdir "$(dirname "$config")/daemon.identity.json"
fi
` + readyCommand + afterReady
	supervisorfixture.WriteExecutable(t, fixture.DaemonPath, daemonSource)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	original := client.Binding()
	candidate := original
	directory := filepath.Join(filepath.Dir(fixture.StateRoot), "installed-pair")
	rootfixture.Directory(t, directory)
	candidate.ClientExecutable, candidate.DaemonExecutable = filepath.Join(directory, "pueue"), filepath.Join(directory, "pueued")
	supervisorfixture.WriteExecutable(t, candidate.ClientExecutable, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, candidate.DaemonExecutable, daemonSource)
	return fixture, original, candidate
}

func TestPublishedPairRestartRecoversLaunchBeforePublication(t *testing.T) {
	testPrivateRestartPublicationFault(t, "block-identity-publication", "identity.pending.json")
}

func TestPublishedPairRestartRecoversInterruptedIdentityPublication(t *testing.T) {
	testPrivateRestartPublicationFault(t, "block-daemon-publication", "daemon.identity.json")
}

func testPrivateRestartPublicationFault(t *testing.T, faultMarker, faultDirectory string) {
	t.Helper()
	fixture, candidate := interruptPrivateRestartPublication(t, faultMarker)
	if err := os.Remove(filepath.Join(filepath.Dir(candidate.ConfigPath), faultDirectory)); err != nil {
		t.Fatal(err)
	}
	if err := reconcilePrivateTestPair(t, fixture, candidate); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 2)
	complete, err := generationhistory.Complete(fixture.StateRoot, candidate)
	if err != nil || !complete {
		t.Fatalf("restart did not finish publication: complete=%t err=%v", complete, err)
	}
}

func interruptPrivateRestartPublication(t *testing.T, faultMarker string) (supervisorfixture.Paths, supervisorref.SupervisorRef) {
	t.Helper()
	fixture, original, candidate := newPrivateReconciliationFixture(t)
	base := filepath.Dir(original.ConfigPath)
	options := privateMigrationTestOptions(fixture.StateRoot, privateTestObservationTimeout)
	waitOwner := privateFixtureDaemonWaitOwner(t)
	startedPID := 0
	options.DaemonWaitOwner = daemonWaitOwnerFunc(func(root string, pid int, done <-chan struct{}) error {
		startedPID = pid
		return waitOwner.RegisterDaemonWait(root, pid, done)
	})
	client := preparePrivateCandidateForTest(t, fixture.StateRoot, candidate.ClientExecutable, candidate.DaemonExecutable, options)
	for _, path := range []string{original.ClientExecutable, original.DaemonExecutable, filepath.Join(base, "ready")} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, faultMarker), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Reconstruct the old binary's recovery-entry snapshot: B actually started
	// and became ready before a crash left its exact historical restart intent.
	if err := startDaemon(t.Context(), fixture.StateRoot, candidate.DaemonExecutable, candidate.ConfigPath, base, options); err != nil {
		t.Fatal(err)
	}
	waitPrivateTransitionReadyForTest(t, fixture.StateRoot, client)
	if pid, found, err := client.privateDaemonPID(); err != nil || !found || pid != startedPID || startedPID <= 0 {
		t.Fatalf("ready target PID differs from actual Start: pid=%d started=%d found=%t err=%v", pid, startedPID, found, err)
	}
	publishTestPairRestartIntent(t, fixture.StateRoot, original, candidate)
	err := WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
		return publishPrivateDaemonIdentityContext(ctx, base, candidate, options.PrivateGenerationGuard)
	})
	if err == nil {
		t.Fatal("publication fault was not exercised")
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 2)
	record, found, err := bootstraprecord.Read(fixture.StateRoot)
	if err != nil || !found || record.Restart == nil || record.Restart.Target != candidate {
		t.Fatalf("exact restart intent lost after actual launch: %+v found=%t err=%v", record, found, err)
	}
	return fixture, candidate
}

func reconcilePrivateTestPair(t *testing.T, fixture supervisorfixture.Paths, candidate supervisorref.SupervisorRef) error {
	t.Helper()
	return WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
		outcome, err := ReconcilePublishedPrivatePairAttemptWithLock(ctx, fixture.StateRoot, func(context.Context) (string, string, error) {
			return candidate.ClientExecutable, candidate.DaemonExecutable, nil
		}, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
		if err != nil {
			return err
		}
		return outcome.ProjectedError()
	})
}

func TestBindReconcileAndReceiptUseCompleteBinding(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	rootID, taskID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	queuefixture.WriteStatus(t, fake.statusPath, rootID, taskID, 7, protocol.StateQueued)
	identity := protocol.Identity{RootID: rootID, TaskID: taskID, SpecSHA256: strings.Repeat("c", 64), MetaSHA256: strings.Repeat("d", 64)}
	observation, err := fake.client.Reconcile(context.Background(), identity)
	if err != nil {
		t.Fatal(err)
	}
	if !observation.Matched || observation.State != protocol.StateQueued || observation.NumericTaskID != 7 {
		t.Fatalf("unexpected observation: %+v", observation)
	}
	receipt, err := observation.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if receipt.NumericTaskID != 7 || receipt.SupervisorRef() != fake.client.Binding() {
		t.Fatalf("receipt lost binding: %+v", receipt)
	}
	if err := supervisorreceipt.ValidateSupervisorReceipt(receipt); err != nil {
		t.Fatal(err)
	}
	var status []string
	for _, invocation := range commandlog.Read(t, fake.logPath) {
		if len(invocation) > 2 && invocation[2] == "status" {
			status = invocation
		}
	}
	want := []string{"-c", fake.configPath, "status", "--json", "label=" + identity.Label()}
	if !slices.Equal(status, want) {
		t.Fatalf("wrong exact task status argv: got=%q want=%q", status, want)
	}
}

func TestReconcileDoesNotParseTheRetainedQueue(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	rootID, taskID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	identity := protocol.Identity{RootID: rootID, TaskID: taskID, SpecSHA256: strings.Repeat("c", 64), MetaSHA256: strings.Repeat("d", 64)}
	large, _ := queuefixture.LargeQueue(t, 0)
	filtered := queuefixture.StatusPayload(t, map[string]any{
		"7": queuefixture.StatusJob(7, identity.Label(), queuefixture.Running()),
	}, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}})
	if len(large) <= protocol.MaxControlBytes {
		t.Fatalf("retained queue fixture has only %d bytes", len(large))
	}
	filteredPath := filepath.Join(filepath.Dir(fake.statusPath), "filtered-status.json")
	if err := os.WriteFile(fake.statusPath, large, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filteredPath, filtered, 0o600); err != nil {
		t.Fatal(err)
	}
	fake.client.options.Environment = append(fake.client.options.Environment, "FAKE_FILTERED_STATUS="+filteredPath)

	observation, err := fake.client.Reconcile(context.Background(), identity)
	if err != nil || !observation.Matched || observation.NumericTaskID != 7 || observation.State != protocol.StateRunning {
		t.Fatalf("reconciliation did not use bounded exact status: observation=%+v err=%v", observation, err)
	}
}
