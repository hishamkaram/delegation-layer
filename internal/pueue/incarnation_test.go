package pueue

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestRecoverPrivateRestoresMissingLogicalBindingForStoppedSupervisor(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	stateRoot := filepath.Join(base, "state")
	rootfixture.WriteState(t, stateRoot)
	clientPath := filepath.Join(base, "pueue")
	daemonPath := filepath.Join(base, "pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, daemonPath, supervisorfixture.Daemon)

	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout}
	first, err := BindPrivate(context.Background(), clientPath, daemonPath, stateRoot, options)
	if err != nil {
		t.Fatal(err)
	}
	saved := first.Binding()
	if err = os.Remove(identityrecord.BindingPath(stateRoot)); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(stateRoot, privatepath.SupervisorDirectory, "ready")); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.RemovePID(t, stateRoot)

	recovery, err := AttemptPrivateRecovery(context.Background(), stateRoot, saved, clientPath, daemonPath, options)
	recovered := recovery.Client()
	assertPrivateRecoverySucceeded(t, recovery, err)
	if recovered.Binding() != saved {
		t.Fatalf("recovery changed the saved supervisor binding: saved=%+v recovered=%+v", saved, recovered.Binding())
	}
	persisted, found, err := bindingrecord.Read(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if !found || !supervisorref.SameSupervisorIdentity(persisted, saved) {
		t.Fatalf("saved logical binding was not restored: found=%t binding=%+v want=%+v", found, persisted, saved)
	}
}

func TestRecoverSavedStartsAndGracefullyStopsRecordedLegacySupervisor(t *testing.T) {
	fake := newFakeSupervisor(t, "normal")
	readyPath := filepath.Join(filepath.Dir(fake.configPath), "legacy-ready")
	shutdownPath := filepath.Join(filepath.Dir(fake.configPath), "legacy-shutdown")
	fake.environment = append(fake.environment, "FAKE_READY="+readyPath, "FAKE_SHUTDOWN_MARKER="+shutdownPath)
	fake.client.options.Environment = fake.environment
	daemonPath := filepath.Join(filepath.Dir(fake.configPath), "pueued")
	supervisorfixture.WriteExecutable(t, daemonPath, `#!/bin/sh
set -eu
config=
while [ "$#" -gt 0 ]; do
  case "$1" in
    -c) config=$2; shift 2 ;;
    *) shift ;;
  esac
done
touch "$(dirname "$config")/legacy-ready"
`)
	saved := fake.client.Binding()
	saved.DaemonExecutable = daemonPath
	saved.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	saved.ClientSHA256, saved.DaemonSHA256 = "", ""
	client, started, err := RecoverSaved(context.Background(), filepath.Dir(fake.configPath), saved, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout, Environment: fake.environment})
	if err != nil {
		t.Fatalf("legacy recovery failed: %v", err)
	}
	if !started || client == nil {
		t.Fatalf("legacy recovery did not report its started daemon: client=%v started=%t", client != nil, started)
	}
	if err := client.Shutdown(context.Background()); err != nil {
		t.Fatalf("legacy shutdown failed: %v", err)
	}
	if err := client.WaitUnavailable(context.Background()); err != nil {
		t.Fatalf("legacy endpoint remained available after shutdown: %v", err)
	}
}

func TestRecoverSavedStopsAlreadyReachableLegacySupervisor(t *testing.T) {
	fake := newFakeSupervisor(t, "normal")
	shutdownPath := filepath.Join(filepath.Dir(fake.configPath), "legacy-shutdown")
	fake.environment = append(fake.environment, "FAKE_SHUTDOWN_MARKER="+shutdownPath)
	saved := fake.client.Binding()
	client, started, err := RecoverSaved(context.Background(), filepath.Dir(fake.configPath), saved, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout, Environment: fake.environment})
	if err != nil {
		t.Fatalf("reachable legacy recovery failed: %v", err)
	}
	if started {
		t.Fatal("reachable legacy supervisor was started a second time")
	}
	if err := client.Shutdown(context.Background()); err != nil {
		t.Fatalf("reachable legacy shutdown failed: %v", err)
	}
	if err := client.WaitUnavailable(context.Background()); err != nil {
		t.Fatalf("reachable legacy endpoint remained available after shutdown: %v", err)
	}
}

func TestRecoverPrivateUsesCurrentPairAfterSavedInstallRemoved(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	oldInstall := filepath.Join(base, "old")
	currentInstall := filepath.Join(base, "current")
	oldClientPath := filepath.Join(oldInstall, "pueue")
	oldDaemonPath := filepath.Join(oldInstall, "pueued")
	currentClientPath := filepath.Join(currentInstall, "pueue")
	currentDaemonPath := filepath.Join(currentInstall, "pueued")
	rootfixture.Directory(t, oldInstall)
	rootfixture.Directory(t, currentInstall)
	supervisorfixture.WriteExecutable(t, oldClientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, oldDaemonPath, supervisorfixture.Daemon)
	supervisorfixture.WriteExecutable(t, currentClientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, currentDaemonPath, supervisorfixture.Daemon)

	first := bindPrivateForTest(t, stateRoot, oldClientPath, oldDaemonPath)
	identityBase := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	daemonIdentityPath := identityrecord.DaemonPath(identityBase)
	supervisorIdentityPath := identityrecord.BindingPath(stateRoot)
	oldDaemonIdentity := fixturefiles.Read(t, daemonIdentityPath)
	oldSupervisorIdentity := fixturefiles.Read(t, supervisorIdentityPath)
	fixturefiles.Append(t, currentDaemonPath, "\n# upgraded daemon pair\n")
	fixturefiles.Remove(t, oldInstall)
	fixturefiles.AssertMissing(t, first.Binding().ClientExecutable)

	recovered := recoverPrivateForTest(t, stateRoot, first.Binding(), currentClientPath, currentDaemonPath)
	if recovered.Binding() != first.Binding() {
		t.Fatalf("recovery changed the durable task supervisor identity: first=%+v recovered=%+v", first.Binding(), recovered.Binding())
	}
	if recovered.runtimeBinding.ClientExecutable != currentClientPath || recovered.runtimeBinding.DaemonExecutable != currentDaemonPath {
		t.Fatalf("recovered client did not use the current executable pair: %+v", recovered.runtimeBinding)
	}
	if err := recovered.Ready(context.Background()); err != nil {
		t.Fatalf("recovered client could not use the current pair to inspect the live endpoint: %v", err)
	}
	if identityAfterAdoption := fixturefiles.Read(t, daemonIdentityPath); !bytes.Equal(identityAfterAdoption, oldDaemonIdentity) {
		t.Fatal("recovery rewrote daemon launch provenance while adopting the existing endpoint")
	}
	if identityAfterAdoption := fixturefiles.Read(t, supervisorIdentityPath); !bytes.Equal(identityAfterAdoption, oldSupervisorIdentity) {
		t.Fatal("recovery rewrote the completed supervisor generation while adopting the existing endpoint")
	}

	fixturefiles.Remove(t, filepath.Join(stateRoot, privatepath.SupervisorDirectory, "ready"))
	recovery, err := AttemptPrivateRecovery(context.Background(), stateRoot, first.Binding(), currentClientPath, currentDaemonPath, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: DefaultObservationTimeout})
	if err != nil || !recovery.PairUnavailable() || recovery.Client() != nil || !errors.Is(recovery.Cause(), protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("stopped missing pair recovery = %+v, err=%v; want missing-pair fact", recovery, err)
	}
	if identityAfterRefusal := fixturefiles.Read(t, daemonIdentityPath); !bytes.Equal(identityAfterRefusal, oldDaemonIdentity) {
		t.Fatal("refused recovery changed daemon launch provenance")
	}
	if identityAfterRefusal := fixturefiles.Read(t, supervisorIdentityPath); !bytes.Equal(identityAfterRefusal, oldSupervisorIdentity) {
		t.Fatal("refused recovery changed the completed supervisor generation")
	}
	supervisorfixture.AssertStarts(t, stateRoot, 1)
}

func TestRecoveredPrivateClientCanStopTaskWithOriginalSupervisorReference(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	oldClientPath, oldDaemonPath := supervisorfixture.InstallPair(t, filepath.Join(base, "old"))
	currentClientPath, currentDaemonPath := supervisorfixture.InstallPair(t, filepath.Join(base, "current"))
	privateRoot := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	statusPath := filepath.Join(privateRoot, "test-status.json")
	killMarker := filepath.Join(privateRoot, "test-kill-task-id")
	// This test verifies recovery preserves the durable stop authority; it does
	// not exercise a short observation timeout. Use the production default so
	// a full -race run cannot turn scheduler contention into a false failure.
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: DefaultObservationTimeout}
	first, err := BindPrivate(context.Background(), oldClientPath, oldDaemonPath, stateRoot, options)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(privateRoot, "test-record-kill"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fixture := newTaskFixture(t, first.Binding())
	submission := createSubmission(t, fixture, first.Binding())
	queuefixture.WriteRunningTask(t, statusPath, submission, 7)
	observation, err := first.Reconcile(context.Background(), identityFromRecord(submission))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := observation.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if err = fixture.taskDir.RecordSupervisorReceipt(*receipt); err != nil {
		t.Fatal(err)
	}
	permit := createStopPermit(t, fixture)
	defer func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()

	fixturefiles.Remove(t, filepath.Join(base, "old"))
	recovered := recoverPrivateForTest(t, stateRoot, first.Binding(), currentClientPath, currentDaemonPath)
	if recovered.Binding() != first.Binding() {
		t.Fatalf("recovery changed the queued task's supervisor reference: first=%+v recovered=%+v", first.Binding(), recovered.Binding())
	}
	result, err := recovered.Stop(context.Background(), permit)
	if err != nil {
		t.Fatalf("recovered private client could not stop the task: %+v %v", result, err)
	}
	if !result.Matched || !result.Attempted || result.Action != "kill" || result.Acknowledged == nil || !*result.Acknowledged {
		t.Fatalf("recovered private client did not complete the authorized stop: %+v", result)
	}
	if got := string(fixturefiles.Read(t, killMarker)); got != "7\n" {
		t.Fatalf("recovered client stopped task %q, want task 7", got)
	}
}

func TestRecoverPrivateBoundsHungBootstrapAndRetainsLock(t *testing.T) {
	fixture := newPrivateStatusFixture(t)
	base := fixture.base
	stateRoot := filepath.Join(base, "state")
	rootfixture.WriteState(t, stateRoot)
	clientPath := filepath.Join(base, "pueue")
	daemonPath := filepath.Join(base, "pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, daemonPath, supervisorfixture.Daemon)
	first, err := BindPrivate(context.Background(), clientPath, daemonPath, stateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout, DaemonWaitOwner: fixture})
	fixture.capture(first, err)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(stateRoot, privatepath.SupervisorDirectory, "ready")); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.RemovePID(t, stateRoot)

	startedMarker := filepath.Join(base, "status-started")
	releaseMarker := fixture.releasePath
	options := Options{
		PrivateGenerationGuard: allowPrivateGenerationForTest{},
		DaemonStartGuard:       allowDaemonStartForTest{},
		// Leave enough time for recovery's version preflight to finish
		// before the deliberately blocked status command consumes the budget.
		ObservationTimeout: time.Second,
		DaemonWaitOwner:    fixture,
		Environment: append(
			os.Environ(),
			"PRIVATE_STATUS_STARTED="+startedMarker,
			"PRIVATE_STATUS_RELEASE="+releaseMarker,
		),
	}
	started := time.Now()
	recovery, err := AttemptPrivateRecovery(context.Background(), stateRoot, first.Binding(), clientPath, daemonPath, options)
	fixture.capture(recovery.Client(), err)
	assertPrivateRecoveryHasNoResult(t, recovery)
	if err == nil {
		t.Fatalf("hung private bootstrap lost its operational error: result=%+v err=%v", recovery, err)
	}
	maxBootstrapDuration := time.Duration(privateBootstrapObservationPhases)*options.ObservationTimeout + 500*time.Millisecond
	if elapsed := time.Since(started); elapsed > maxBootstrapDuration {
		t.Fatalf("private recovery exceeded its bounded budget: elapsed=%s limit=%s", elapsed, maxBootstrapDuration)
	}
	var inFlight *InFlightError
	if !errors.As(err, &inFlight) || inFlight.Pending == nil {
		t.Fatalf("private recovery lost its pending ownership: %v", err)
	}
	if !strings.Contains("\x00"+strings.Join(inFlight.Pending.Args(), "\x00")+"\x00", "\x00status\x00") {
		t.Fatalf("private recovery timed out before the blocked status probe: %q", inFlight.Pending.Args())
	}
	waitForPrivateFixtureMarker(t, startedMarker)

	lockContext, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	deferredLock, lockErr := acquireBootstrapLock(lockContext, filepath.Join(stateRoot, privatepath.SupervisorDirectory, "bootstrap.lock"))
	cancel()
	if deferredLock != nil {
		if closeErr := closeBootstrapLock(deferredLock); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	if !errors.Is(lockErr, context.DeadlineExceeded) {
		t.Fatalf("bootstrap lock was released while readiness was still running: %v", lockErr)
	}
	releasePrivateStatus(t, releaseMarker)
	if !awaitPendingNaturally(inFlight.Pending, hanglimit.Duration) {
		t.Fatal("hung readiness process remained in flight")
	}
	lock, lockErr := acquireBootstrapLock(context.Background(), filepath.Join(stateRoot, privatepath.SupervisorDirectory, "bootstrap.lock"))
	if lockErr != nil {
		t.Fatal(lockErr)
	}
	if err = closeBootstrapLock(lock); err != nil {
		t.Fatal(err)
	}
}

func TestStartPrivateRepublishesIdentityAfterGracefulShutdown(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	clientPath := filepath.Join(base, "pueue")
	oldDaemonPath := filepath.Join(base, "old-pueued")
	currentDaemonPath := filepath.Join(base, "current-pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, oldDaemonPath, supervisorfixture.Daemon)
	supervisorfixture.WriteExecutable(t, currentDaemonPath, supervisorfixture.Daemon+"\n# current bundle\n")

	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: 10 * time.Second}
	options.DaemonWaitOwner, _ = ownPrivateRecoveryDaemonWaits(t, stateRoot)
	legacy, err := BindPrivate(t.Context(), clientPath, oldDaemonPath, stateRoot, options)
	if err != nil {
		t.Fatal(err)
	}
	ownPrivateMigrationTestClient(t, legacy)
	legacyIdentity := supervisorfixture.ReadIdentity(t, stateRoot)
	var current *Client
	err = WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		var prepareErr error
		current, prepareErr = PreparePrivateForMigrationWithLock(ctx, clientPath, currentDaemonPath, stateRoot, options)
		return prepareErr
	})
	if err != nil {
		t.Fatal(err)
	}
	ownPrivateMigrationTestClient(t, current)
	if got := supervisorfixture.ReadIdentity(t, stateRoot); got != legacyIdentity {
		t.Fatalf("reachable upgrade rewrote identity before migration: got=%+v legacy=%+v", got, legacyIdentity)
	}
	if err = current.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = current.WaitUnavailable(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		return current.StartPrivate(ctx, stateRoot)
	}); err != nil {
		t.Fatalf("restart failed: %v binding=%+v runtime=%+v", err, current.Binding(), current.RuntimeBinding())
	}
	want := migration.ForBinding(current.Binding())
	if want.Executable != currentDaemonPath {
		t.Fatalf("migration preparation retained old daemon provenance: %+v", want)
	}
	if got := supervisorfixture.ReadIdentity(t, stateRoot); got != want {
		t.Fatalf("migration did not atomically repin current identity: got=%+v want=%+v", got, want)
	}
}

func TestIsPrivateConfigRejectsExistingUnownedSupervisorConfig(t *testing.T) {
	stateRoot := filepath.Join(testsupport.CanonicalTemp(t), "state")
	privateBase := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := os.MkdirAll(privateBase, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(supervisorroot.ConfigPath(stateRoot), []byte("external"), 0o600); err != nil {
		t.Fatal(err)
	}
	if supervisorroot.IsPrivateConfig(stateRoot, supervisorroot.ConfigPath(stateRoot)) {
		t.Fatal("existing supervisor config without a Delegate state root was treated as private")
	}
}

func TestPrivateSupervisorLogicalDriftIsDetected(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	if drift, err := bindingrecord.LogicalDrift(fixture.StateRoot, client.Binding()); err != nil || drift {
		t.Fatalf("matching private supervisor was reported as logically drifted: drift=%v err=%v", drift, err)
	}
	drifted := client.Binding()
	drifted.ConfigDigest = strings.Repeat("a", 64)
	if drift, err := bindingrecord.LogicalDrift(fixture.StateRoot, drifted); err != nil || !drift {
		t.Fatalf("logical private supervisor drift was not detected: drift=%v err=%v", drift, err)
	}
}

func TestMigratePrivateSupervisorWithLockRepinsDriftedIdentity(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	clientPath := filepath.Join(base, "pueue")
	oldDaemonPath := filepath.Join(base, "old-pueued")
	currentDaemonPath := filepath.Join(base, "current-pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, oldDaemonPath, supervisorfixture.Daemon)
	supervisorfixture.WriteExecutable(t, currentDaemonPath, supervisorfixture.Daemon+"\n# current bundle\n")
	options := privateMigrationTestOptions(stateRoot, privateTestObservationTimeout)
	options.DaemonWaitOwner, _ = ownPrivateRecoveryDaemonWaits(t, stateRoot)
	legacy := bindPrivateSetupForTest(t, stateRoot, clientPath, oldDaemonPath, options)
	ownPrivateMigrationTestClient(t, legacy)
	legacyIdentity := supervisorfixture.ReadIdentity(t, stateRoot)
	current := preparePrivateCandidateForTest(t, stateRoot, clientPath, currentDaemonPath, legacy.options)
	if got := supervisorfixture.ReadIdentity(t, stateRoot); got != legacyIdentity {
		t.Fatalf("reachable upgrade rewrote identity before migration: got=%+v legacy=%+v", got, legacyIdentity)
	}
	if err := WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		return current.MigratePrivateSupervisorWithLock(ctx, stateRoot)
	}); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.AssertPair(t, stateRoot, currentDaemonPath)
	if _, err := os.Stat(recoverybinding.RecordPath(stateRoot)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("completed private migration retained recovery record: %v", err)
	}
	supervisorfixture.AssertStarts(t, stateRoot, 2)
}

func TestPreparePrivateForMigrationDoesNotProbeChangedEndpoint(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	clientPath := filepath.Join(base, "pueue")
	daemonPath := filepath.Join(base, "pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, daemonPath, supervisorfixture.Daemon)
	bindPrivateSetupForTest(t, stateRoot, clientPath, daemonPath, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
	statusStarted := filepath.Join(base, "status-started")
	releaseStatus := filepath.Join(base, "release-status")
	environment := append(
		os.Environ(),
		"PRIVATE_STATUS_STARTED="+statusStarted,
		"PRIVATE_STATUS_RELEASE="+releaseStatus,
	)
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	if err := WithBootstrapLock(ctx, stateRoot, func() error {
		current, err := PreparePrivateForMigrationWithLock(ctx, clientPath, daemonPath, stateRoot, Options{
			PrivateGenerationGuard: allowPrivateGenerationForTest{},
			DaemonStartGuard:       allowDaemonStartForTest{},
			ObservationTimeout:     privateTestObservationTimeout,
			Environment:            environment,
		})
		if err != nil {
			return err
		}
		return current.Close()
	}); err != nil {
		t.Fatalf("migration preparation probed an unavailable successor endpoint: %v", err)
	}
	if _, err := os.Stat(statusStarted); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("migration preparation launched a successor status probe: %v", err)
	}
}
