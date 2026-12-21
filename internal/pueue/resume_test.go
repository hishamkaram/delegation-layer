package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/ownerpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestPendingPrivateMigrationResumesPersistedPID(t *testing.T) {
	fixture := supervisorfixture.New(t)
	options := privateMigrationTestOptions(fixture.StateRoot, 10*time.Second)
	legacy := bindPrivateSetupForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath, options)
	nextPath := filepath.Join(filepath.Dir(fixture.DaemonPath), "proof-successor")
	supervisorfixture.WriteExecutable(t, nextPath, supervisorfixture.Daemon+"\n# successor\n")
	current := preparePrivateCandidateForTest(t, fixture.StateRoot, fixture.ClientPath, nextPath, options)
	var err error
	base := filepath.Dir(current.Binding().ConfigPath)
	pending := migration.Record{SchemaVersion: task.SchemaVersion, Legacy: migration.ForBinding(legacy.Binding()), Successor: migration.ForBinding(current.Binding())}
	if err = publishPrivateMigrationRecord(base, pending.Legacy, pending.Successor); err != nil {
		t.Fatal(err)
	}
	saved := pending
	saved.LegacyPID, _, err = legacy.privateDaemonPID()
	if err != nil {
		t.Fatal(err)
	}
	if err = replacePrivateMigrationRecord(base, pending, saved); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), PrivateControlTimeout(options))
	defer cancel()
	err = WithBootstrapLock(ctx, fixture.StateRoot, func() error { return current.MigratePrivateSupervisorWithLock(ctx, fixture.StateRoot) })
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	supervisorfixture.AssertPair(t, fixture.StateRoot, nextPath)
	if _, found, err := migrationjournal.Read(base); err != nil || found {
		t.Fatalf("journal not cleared: found=%v error=%v", found, err)
	}
}

func TestPendingPrivateMigrationAfterDispatchedShutdownWaitsForRecordedPID(t *testing.T) {
	fixture := supervisorfixture.New(t)
	shutdownMarker := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "shutdown-marker")
	options := privateMigrationTestOptions(fixture.StateRoot, 10*time.Second)
	options.Environment = append(os.Environ(), "PRIVATE_SHUTDOWN_MARKER="+shutdownMarker)
	legacy := bindPrivateSetupForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath, options)
	nextPath := filepath.Join(filepath.Dir(fixture.DaemonPath), "proof-successor")
	supervisorfixture.WriteExecutable(t, nextPath, supervisorfixture.Daemon+"\n# successor\n")
	current := preparePrivateCandidateForTest(t, fixture.StateRoot, fixture.ClientPath, nextPath, options)
	base := filepath.Dir(current.Binding().ConfigPath)
	pending := migration.Record{
		SchemaVersion: task.SchemaVersion,
		Legacy:        migration.ForBinding(legacy.Binding()),
		Successor:     migration.ForBinding(current.Binding()),
	}
	if err := publishPrivateMigrationRecord(base, pending.Legacy, pending.Successor); err != nil {
		t.Fatal(err)
	}
	dispatched := pending
	var err error
	process, present, err := legacy.privateDaemonProcessIdentity()
	if err != nil || !present {
		t.Fatal(err)
	}
	dispatched.LegacyPID = process.PID
	dispatched.LegacyProcessStart = process.StartToken
	dispatched.LegacyShutdownRequested = true
	dispatched.LegacyShutdownDispatched = true
	if err = replacePrivateMigrationRecord(base, pending, dispatched); err != nil {
		t.Fatal(err)
	}
	if recorded, found, loadErr := migrationjournal.Read(base); loadErr != nil || !found || !recorded.LegacyShutdownDispatched {
		t.Fatalf("shutdown phase was not durable before dispatch: record=%+v found=%t err=%v", recorded, found, loadErr)
	}
	if err = legacy.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	fixturefiles.Remove(t, shutdownMarker)

	ctx, cancel := context.WithTimeout(context.Background(), PrivateControlTimeout(options))
	defer cancel()
	err = WithBootstrapLock(ctx, fixture.StateRoot, func() error {
		return current.MigratePrivateSupervisorWithLock(ctx, fixture.StateRoot)
	})
	if err != nil {
		t.Fatalf("resume after dispatched shutdown failed: %v", err)
	}
	supervisorfixture.AssertPair(t, fixture.StateRoot, nextPath)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 2)
	fixturefiles.AssertMissing(t, shutdownMarker)
	if _, found, err := migrationjournal.Read(base); err != nil || found {
		t.Fatalf("journal not cleared after dispatched shutdown: found=%v error=%v", found, err)
	}
}

func TestPrivateMigrationRetriesKnownPreStartShutdownFailure(t *testing.T) {
	fixture := supervisorfixture.New(t)
	var removed atomic.Bool
	var shutdownStarts atomic.Int32
	options := privateMigrationRetryOptions(t, fixture, &removed, &shutdownStarts)
	legacy, current, nextPath := setupPrivateMigrationRetry(t, fixture, options)
	t.Cleanup(func() {
		cleanupPrivateMigrationRetry(t, current)
	})

	if err := runPrivateMigrationRetryAttempt(t, fixture.StateRoot, current, options); err == nil {
		t.Fatal("migration succeeded after a pre-Start shutdown failure")
	}
	assertPrivateMigrationRetryPending(t, fixture.StateRoot, &shutdownStarts)
	restorePrivateMigrationRetryPredecessor(t, fixture, legacy)

	if err := runPrivateMigrationRetryAttempt(t, fixture.StateRoot, current, options); err != nil {
		t.Fatalf("retryable shutdown request did not recover: %v", err)
	}
	assertPrivateMigrationRetryCompleted(t, fixture.StateRoot, nextPath, &shutdownStarts)
}

func privateMigrationRetryOptions(t *testing.T, fixture supervisorfixture.Paths, removed *atomic.Bool, shutdownStarts *atomic.Int32) Options {
	t.Helper()
	options := privateMigrationTestOptions(fixture.StateRoot, privateTestObservationTimeout)
	options.Observer = privateMigrationRetryObserver(t, fixture, removed, shutdownStarts)
	return options
}

func privateMigrationRetryObserver(t *testing.T, fixture supervisorfixture.Paths, removed *atomic.Bool, shutdownStarts *atomic.Int32) func(protocol.CommandEvent) {
	t.Helper()
	return func(event protocol.CommandEvent) {
		observePrivateMigrationRetryEvent(t, fixture, removed, shutdownStarts, event)
	}
}

func observePrivateMigrationRetryEvent(t *testing.T, fixture supervisorfixture.Paths, removed *atomic.Bool, shutdownStarts *atomic.Int32, event protocol.CommandEvent) {
	t.Helper()
	if len(event.Argv) == 0 || event.Argv[len(event.Argv)-1] != "shutdown" {
		return
	}
	if event.Stage == "entry" && removed.CompareAndSwap(false, true) {
		if err := os.Remove(fixture.ClientPath); err != nil {
			t.Errorf("remove client before shutdown Start: %v", err)
		}
	}
	if event.Stage == "started" {
		shutdownStarts.Add(1)
	}
}

func setupPrivateMigrationRetry(t *testing.T, fixture supervisorfixture.Paths, options Options) (*Client, *Client, string) {
	t.Helper()
	legacy := bindPrivateSetupForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath, options)
	nextPath := filepath.Join(filepath.Dir(fixture.DaemonPath), "retry-successor")
	supervisorfixture.WriteExecutable(t, nextPath, supervisorfixture.Daemon+"\n# retry successor\n")
	current := preparePrivateCandidateForTest(t, fixture.StateRoot, fixture.ClientPath, nextPath, options)
	return legacy, current, nextPath
}

func cleanupPrivateMigrationRetry(t *testing.T, current *Client) {
	t.Helper()
	if err := current.Shutdown(context.Background()); err != nil {
		t.Logf("cleanup successor: %v", err)
	}
}

func runPrivateMigrationRetryAttempt(t *testing.T, stateRoot string, current *Client, options Options) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), PrivateControlTimeout(options))
	err := WithBootstrapLock(ctx, stateRoot, func() error {
		return current.MigratePrivateSupervisorWithLock(ctx, stateRoot)
	})
	cancel()
	return err
}

func assertPrivateMigrationRetryPending(t *testing.T, stateRoot string, shutdownStarts *atomic.Int32) {
	t.Helper()
	pending, found, loadErr := migrationjournal.Read(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	if loadErr != nil || !found {
		t.Fatalf("retryable shutdown request was not retained: record=%+v found=%t err=%v", pending, found, loadErr)
	}
	if !pending.LegacyShutdownRequested || pending.LegacyShutdownDispatched || pending.LegacyStopped || pending.LegacyProcessStart == "" {
		t.Fatalf("pre-Start failure advanced the shutdown phase: %+v", pending)
	}
	if got := shutdownStarts.Load(); got != 0 {
		t.Fatalf("failed shutdown reported %d successful starts, want zero", got)
	}
}

func restorePrivateMigrationRetryPredecessor(t *testing.T, fixture supervisorfixture.Paths, legacy *Client) {
	t.Helper()
	supervisorfixture.WriteExecutable(t, fixture.ClientPath, supervisorfixture.Client)
	reachable, reachableErr := legacy.Reachable(context.Background())
	if reachableErr != nil || !reachable {
		t.Fatalf("predecessor was not preserved after pre-Start failure: reachable=%t err=%v", reachable, reachableErr)
	}
}

func assertPrivateMigrationRetryCompleted(t *testing.T, stateRoot, nextPath string, shutdownStarts *atomic.Int32) {
	t.Helper()
	if got := shutdownStarts.Load(); got != 1 {
		t.Fatalf("recovery started %d shutdown commands, want one", got)
	}
	supervisorfixture.AssertPair(t, stateRoot, nextPath)
	if _, found, err := migrationjournal.Read(filepath.Join(stateRoot, privatepath.SupervisorDirectory)); err != nil || found {
		t.Fatalf("completed retry left migration journal: found=%t err=%v", found, err)
	}
}

func TestRecoverPrivateDoesNotRestartDispatchedPredecessor(t *testing.T) {
	fixture := supervisorfixture.New(t)
	shutdownMarker := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "shutdown-marker")
	options := privateMigrationTestOptions(fixture.StateRoot, 10*time.Second)
	options.Environment = append(os.Environ(), "PRIVATE_SHUTDOWN_MARKER="+shutdownMarker)
	legacy := bindPrivateSetupForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath, options)
	nextPath := filepath.Join(filepath.Dir(fixture.DaemonPath), "proof-successor")
	supervisorfixture.WriteExecutable(t, nextPath, supervisorfixture.Daemon+"\n# successor\n")
	current := preparePrivateCandidateForTest(t, fixture.StateRoot, fixture.ClientPath, nextPath, options)
	t.Cleanup(func() {
		if err := current.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	if err := legacy.PersistPrivateRecoveryBinding(fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	base := filepath.Dir(current.Binding().ConfigPath)
	pending := migration.Record{
		SchemaVersion: task.SchemaVersion,
		Legacy:        migration.ForBinding(legacy.Binding()),
		Successor:     migration.ForBinding(current.Binding()),
	}
	if err := publishPrivateMigrationRecord(base, pending.Legacy, pending.Successor); err != nil {
		t.Fatal(err)
	}
	dispatched := pending
	var err error
	process, present, err := legacy.privateDaemonProcessIdentity()
	if err != nil || !present {
		t.Fatal(err)
	}
	dispatched.LegacyPID = process.PID
	dispatched.LegacyProcessStart = process.StartToken
	dispatched.LegacyShutdownRequested = true
	dispatched.LegacyShutdownDispatched = true
	if err = replacePrivateMigrationRecord(base, pending, dispatched); err != nil {
		t.Fatal(err)
	}
	if err = legacy.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	fixturefiles.Remove(t, shutdownMarker)

	recovery, err := AttemptPrivateRecovery(context.Background(), fixture.StateRoot, legacy.Binding(), fixture.ClientPath, fixture.DaemonPath, options)
	assertPrivateRecoveryHasNoResult(t, recovery)
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("dispatched predecessor was recovered: result=%+v err=%v", recovery, err)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
	fixturefiles.AssertMissing(t, shutdownMarker)
	stopped, found, err := migrationjournal.Read(base)
	if err != nil || !found || !stopped.LegacyStopped {
		t.Fatalf("recovery did not record predecessor absence: record=%+v found=%t error=%v", stopped, found, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), PrivateControlTimeout(options))
	defer cancel()
	if err = WithBootstrapLock(ctx, fixture.StateRoot, func() error {
		return current.MigratePrivateSupervisorWithLock(ctx, fixture.StateRoot)
	}); err != nil {
		t.Fatalf("successor was not launched after predecessor absence: %v", err)
	}
	supervisorfixture.AssertPair(t, fixture.StateRoot, nextPath)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 2)
	fixturefiles.AssertMissing(t, shutdownMarker)
}

func TestPendingPrivateMigrationResumesPublishedSuccessor(t *testing.T) {
	for _, upgrade := range []bool{false, true} {
		t.Run(fmt.Sprintf("later-installation=%v", upgrade), func(t *testing.T) {
			testResumePublishedPrivateSuccessor(t, upgrade)
		})
	}
}

func testResumePublishedPrivateSuccessor(t *testing.T, upgrade bool) {
	t.Helper()
	fixture := supervisorfixture.New(t)
	options := privateMigrationTestOptions(fixture.StateRoot, 10*time.Second)
	legacy := bindPrivateSetupForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath, options)
	ownPrivateMigrationTestClient(t, legacy)
	options = legacy.options
	nextPath := filepath.Join(filepath.Dir(fixture.DaemonPath), "proof-successor")
	supervisorfixture.WriteExecutable(t, nextPath, supervisorfixture.Daemon+"\n# successor\n")
	current := preparePrivateCandidateForTest(t, fixture.StateRoot, fixture.ClientPath, nextPath, options)
	var err error
	base := filepath.Dir(current.Binding().ConfigPath)
	pending := migration.Record{SchemaVersion: task.SchemaVersion, Legacy: migration.ForBinding(legacy.Binding()), Successor: migration.ForBinding(current.Binding())}
	if err = publishPrivateMigrationRecord(base, pending.Legacy, pending.Successor); err != nil {
		t.Fatal(err)
	}
	saved := pending
	saved.LegacyPID, _, err = legacy.privateDaemonPID()
	if err != nil {
		t.Fatal(err)
	}
	if err = replacePrivateMigrationRecord(base, pending, saved); err != nil {
		t.Fatal(err)
	}
	if err = legacy.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = legacy.WaitUnavailableWithPID(context.Background(), saved.LegacyPID); err != nil {
		t.Fatal(err)
	}
	stopped := saved
	stopped.LegacyStopped = true
	if err = replacePrivateMigrationRecord(base, saved, stopped); err != nil {
		t.Fatal(err)
	}
	if err = WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
		return current.StartPrivate(ctx, fixture.StateRoot)
	}); err != nil {
		t.Fatal(err)
	}
	if upgrade {
		latestPath := filepath.Join(filepath.Dir(fixture.DaemonPath), "latest-successor")
		supervisorfixture.WriteExecutable(t, latestPath, supervisorfixture.Daemon+"\n# latest successor\n")
		current, err = BindPrivate(context.Background(), fixture.ClientPath, latestPath, fixture.StateRoot, options)
		if err != nil {
			t.Fatal(err)
		}
		ownPrivateMigrationTestClient(t, current)
	}
	ctx, cancel := context.WithTimeout(context.Background(), PrivateControlTimeout(options))
	defer cancel()
	err = WithBootstrapLock(ctx, fixture.StateRoot, func() error { return current.MigratePrivateSupervisorWithLock(ctx, fixture.StateRoot) })
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	assertPublishedPrivateSuccessorReplay(t, current, stopped)
}

func assertPublishedPrivateSuccessorReplay(t *testing.T, current *Client, stopped migration.Record) {
	t.Helper()
	base := filepath.Dir(stopped.Successor.ConfigPath)
	root := filepath.Dir(base)
	supervisorfixture.AssertPair(t, root, stopped.Successor.Executable)
	if err := current.Ready(t.Context()); err != nil {
		t.Fatalf("accepted successor is not ready after replay: %v", err)
	}
	history, found, err := migrationhistory.Read(base)
	if err != nil || !found || len(history.Migrations) != 1 || history.Migrations[0] != stopped {
		t.Fatalf("replay changed the accepted stopped edge: history=%+v found=%t err=%v", history, found, err)
	}
	supervisorfixture.AssertStarts(t, root, 2)
	_, pending, migrationErr := migrationjournal.Read(base)
	if migrationErr != nil || pending {
		t.Fatalf("journal not cleared: found=%v error=%v", pending, migrationErr)
	}
}

// The real journal and production Complete path run actual finite bound control
// commands through their external Start/Wait owner. The predecessor process and
// its still-open owned Wait are modeled data, not native daemon closure proof.
func TestUpgradeAcknowledgedShutdownDoesNotResendBeforePredecessorClosure(t *testing.T) {
	f, commands := newShutdownAcknowledgmentFixture(t)
	authorized, err := f.advance(t)
	if err != nil || authorized.Phase != upgradestate.UpgradeAuthorized {
		t.Fatalf("empty predecessor was not authorized: phase=%s err=%v", authorized.Phase, err)
	}
	first, firstErr := completeNativeUpgrade(t, f.pin, f.accepted.OperationID, f.options, func(context.Context) (string, string, error) {
		return f.currentClient, f.currentDaemon, nil
	})
	assertShutdownAcknowledgmentPending(t, f, first, firstErr)
	if commands.entries.Load() != 1 || commands.starts.Load() != 1 || commands.completed.Load() != 1 || commands.exit.Load() != 0 {
		t.Fatalf("first shutdown lacks one clean actual command completion: entries=%d starts=%d completed=%d exit=%d",
			commands.entries.Load(), commands.starts.Load(), commands.completed.Load(), commands.exit.Load())
	}
	before := loadUnclosedAcknowledgedShutdown(t, f)
	authority := upgradeRetryTransportAuthority(t, f)
	// Protocol counterexample: a successful shutdown response can precede daemon
	// closure while its exact endpoint still answers ready. No process is started.
	fixturefiles.WriteBytes(t, filepath.Join(f.stored.base, "ready"), nil)
	second, secondErr := completeNativeUpgrade(t, f.pin, f.accepted.OperationID, f.options, func(context.Context) (string, string, error) {
		t.Error("retained migration reselected its target")
		return "", "", protocol.ErrConfiguration
	})
	assertShutdownAcknowledgmentPending(t, f, second, secondErr)
	if commands.entries.Load() != 1 || commands.starts.Load() != 1 || commands.completed.Load() != 1 {
		t.Errorf("acknowledged shutdown was resent before predecessor closure: entries=%d starts=%d completed=%d; want one each",
			commands.entries.Load(), commands.starts.Load(), commands.completed.Load())
	}
	assertUpgradeRetryTransportFences(t, f, before, authority)
	f.options.DaemonWaitOwner = upgradeSettlementFixture{err: errors.Join(upgradestate.ErrPrivateUpgradePending, os.ErrPermission)}
	_, waitErr := completeNativeUpgrade(t, f.pin, f.accepted.OperationID, f.options, func(context.Context) (string, string, error) {
		t.Error("acknowledged migration reselected its target after a Wait fault")
		return "", "", protocol.ErrConfiguration
	})
	if !errors.Is(waitErr, os.ErrPermission) || commands.starts.Load() != 1 {
		t.Fatalf("acknowledgement hid a mixed Wait fault or resent shutdown: starts=%d err=%v", commands.starts.Load(), waitErr)
	}
	assertUpgradeRetryTransportFences(t, f, before, authority)
}

type shutdownAcknowledgmentCommands struct {
	entries   atomic.Int32
	starts    atomic.Int32
	completed atomic.Int32
	exit      atomic.Int32
}

func newShutdownAcknowledgmentFixture(t *testing.T) (*upgradeAliasReplayFixture, *shutdownAcknowledgmentCommands) {
	t.Helper()
	f := newUpgradeAliasReplayFixture(t, false)
	f.options.ControlOwnerExecutable = ownerpath.Executable(t)
	f.options.ObservationTimeout = DefaultObservationTimeout
	f.options.PrivateTerminalEventRunner = supervisorfixture.InstalledCallback(t, f.stored.root)
	f.options.DaemonWaitOwner = upgradeSettlementFixture{owned: true}
	f.options.processObserver = func(pid int) (processid.Observation, error) {
		if pid != 123 {
			return processid.Observation{}, protocol.ErrBinding
		}
		return processid.Observation{Present: true, StartToken: "fixture-acknowledged-predecessor"}, nil
	}
	writeUpgradeAliasReplayRows(t, f.stored.base, 0)
	if err := os.MkdirAll(filepath.Join(f.stored.base, "run"), 0o700); err != nil {
		t.Fatal(err)
	}
	fixturefiles.WriteBytes(t, filepath.Join(f.stored.base, "run", "pueue.pid"), []byte("123\n"))
	commands := &shutdownAcknowledgmentCommands{}
	f.options.Observer = func(event protocol.CommandEvent) {
		f.observeCommand(event)
		if !slices.Contains(event.Argv, "shutdown") {
			return
		}
		switch event.Stage {
		case "entry":
			commands.entries.Add(1)
		case "started":
			commands.starts.Add(1)
		case "completed":
			commands.exit.Store(int32(event.ExitCode))
			commands.completed.Add(1)
		}
	}
	return f, commands
}

func assertShutdownAcknowledgmentPending(t *testing.T, f *upgradeAliasReplayFixture, observed upgradestate.PrivateUpgradeObservation, cause error) {
	t.Helper()
	var pending *upgradestate.PrivateUpgradeError
	if !errors.As(cause, &pending) || pending.ReasonCode != "predecessor_wait_pending" || !errors.Is(cause, upgradestate.ErrPrivateUpgradePending) ||
		observed.OperationID != f.accepted.OperationID || observed.Phase != upgradestate.UpgradeMigrating || observed.Completed {
		t.Fatalf("owned open predecessor Wait did not remain exact-operation pending: operation=%s phase=%s completed=%t err=%v",
			observed.OperationID, observed.Phase, observed.Completed, cause)
	}
}

func loadUnclosedAcknowledgedShutdown(t *testing.T, f *upgradeAliasReplayFixture) migration.Record {
	t.Helper()
	record, found, err := migrationjournal.Read(f.stored.base)
	if err != nil || !found || !record.LegacyShutdownRequested || !record.LegacyShutdownDispatched || !record.LegacyShutdownAcknowledged || record.LegacyStopped ||
		record.UpgradeGeneration.OperationID != f.accepted.OperationID || record.UpgradeGeneration.AcceptedStart {
		t.Fatalf("clean shutdown acknowledgement invented closure or lost its retained migration: found=%t record=%+v err=%v", found, record, err)
	}
	return record
}

func TestOrdinaryMigrationShutdownAcknowledgmentIsMonotonicAndRetainedInHistory(t *testing.T) {
	f := newGenerationGuardFixture(t)
	initial, acknowledged, shutdowns := acknowledgeOrdinaryShutdown(t, f)
	for _, mutate := range []func(*migration.Record){
		func(record *migration.Record) { record.LegacyShutdownAcknowledged = false },
		func(record *migration.Record) { record.LegacyPID++ },
		func(record *migration.Record) { record.LegacyProcessStart = "another-predecessor" },
	} {
		replacement := acknowledged
		mutate(&replacement)
		if err := replacePrivateMigrationRecord(f.base, acknowledged, replacement); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
			t.Fatalf("acknowledged shutdown changed its durable fact or predecessor birth: %v", err)
		}
	}
	if err := replacePrivateMigrationRecord(f.base, initial, initial); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("stale pre-acknowledgement writer replaced the canonical record: %v", err)
	}
	stopped := observeOrdinaryAcknowledgedClosure(t, f, acknowledged, shutdowns)
	if err := appendPrivateMigrationHistory(f.base, stopped); err != nil {
		t.Fatal(err)
	}
	history, found, err := migrationhistory.Read(f.base)
	if err != nil || !found || len(history.Migrations) != 1 || history.Migrations[0] != stopped {
		t.Fatalf("completed history lost acknowledged shutdown: found=%t history=%+v err=%v", found, history, err)
	}
}

func acknowledgeOrdinaryShutdown(t *testing.T, f generationGuardFixture) (migration.Record, migration.Record, *atomic.Int32) {
	t.Helper()
	initial := f.record
	initial.LegacyPID, initial.LegacyProcessStart = 123, "ordinary-predecessor"
	initial.LegacyShutdownRequested = true
	if err := publishPrivateMigrationState(f.base, initial); err != nil {
		t.Fatal(err)
	}
	shutdowns := &atomic.Int32{}
	f.client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "started" && slices.Contains(event.Argv, "shutdown") {
			shutdowns.Add(1)
		}
	}
	var acknowledged migration.Record
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		var dispatched bool
		var shutdownErr error
		acknowledged, dispatched, shutdownErr = requestPrivateMigrationShutdown(ctx, f.base, f.client, initial)
		if shutdownErr == nil && !dispatched {
			t.Error("ordinary shutdown was not dispatched")
		}
		return shutdownErr
	})
	if err != nil || !acknowledged.LegacyShutdownAcknowledged || acknowledged.LegacyStopped || shutdowns.Load() != 1 {
		t.Fatalf("ordinary actual command did not record acknowledgement separately from closure: shutdowns=%d record=%+v err=%v", shutdowns.Load(), acknowledged, err)
	}
	return initial, acknowledged, shutdowns
}

func observeOrdinaryAcknowledgedClosure(t *testing.T, f generationGuardFixture, acknowledged migration.Record, shutdowns *atomic.Int32) migration.Record {
	t.Helper()
	fixturefiles.WriteBytes(t, filepath.Join(f.base, "ready"), nil)
	var observations atomic.Int32
	options := f.client.options
	// These are deterministic model observations: still present at entry, then
	// absent at the closure owner's next check. No native process is fabricated.
	options.processObserver = func(int) (processid.Observation, error) {
		if observations.Add(1) == 1 {
			return processid.Observation{Present: true, StartToken: acknowledged.LegacyProcessStart}, nil
		}
		return processid.Observation{}, nil
	}
	var stopped migration.Record
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		var observeErr error
		stopped, observeErr = observeDispatchedPrivateMigrationShutdown(ctx, f.base, f.client.Binding(), acknowledged, options)
		return observeErr
	})
	if err != nil || !stopped.LegacyStopped || !stopped.LegacyShutdownAcknowledged || observations.Load() != 2 || shutdowns.Load() != 1 {
		t.Fatalf("ordinary acknowledged retry resent control or skipped absence observation: observations=%d shutdowns=%d record=%+v err=%v", observations.Load(), shutdowns.Load(), stopped, err)
	}
	return stopped
}

func TestUpgradeLegacyDispatchedShutdownWithoutAcknowledgmentCanResend(t *testing.T) {
	f, pending := upgradeUnclosedMigrationFixture(t, true)
	options := f.client.options
	options.ControlOwnerExecutable = ownerpath.Executable(t)
	options.ObservationTimeout = DefaultObservationTimeout
	options.DaemonWaitOwner = upgradeSettlementFixture{owned: true}
	options.processObserver = func(int) (processid.Observation, error) {
		return processid.Observation{Present: true, StartToken: pending.LegacyProcessStart}, nil
	}
	var starts atomic.Int32
	options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "started" && slices.Contains(event.Argv, "shutdown") {
			starts.Add(1)
		}
	}
	fixturefiles.WriteBytes(t, filepath.Join(f.base, "ready"), nil)
	var after migration.Record
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		var observeErr error
		after, observeErr = observeDispatchedPrivateMigrationShutdown(ctx, f.base, f.client.Binding(), pending, options)
		return observeErr
	})
	var progress *upgradestate.PrivateUpgradeError
	if !errors.As(err, &progress) || progress.ReasonCode != "predecessor_wait_pending" || starts.Load() != 1 ||
		!after.LegacyShutdownAcknowledged || after.LegacyStopped || after.UpgradeGeneration.AcceptedStart {
		t.Fatalf("legacy dispatched record did not conservatively recover one clean request without closure: starts=%d record=%+v err=%v", starts.Load(), after, err)
	}
}

func TestOrdinaryFailedShutdownDoesNotGainAcknowledgment(t *testing.T) {
	f := newGenerationGuardFixture(t)
	requested := f.record
	requested.LegacyPID, requested.LegacyProcessStart = 123, "refused-predecessor"
	requested.LegacyShutdownRequested = true
	if err := publishPrivateMigrationState(f.base, requested); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.WriteExecutable(t, f.client.Binding().ClientExecutable, "#!/bin/sh\nexit 7\n")
	var starts atomic.Int32
	f.client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "started" && slices.Contains(event.Argv, "shutdown") {
			starts.Add(1)
		}
	}
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		_, _, shutdownErr := requestPrivateMigrationShutdown(ctx, f.base, f.client, requested)
		return shutdownErr
	})
	after, found, readErr := migrationjournal.Read(f.base)
	if err == nil || !errors.Is(err, protocol.ErrBinding) || starts.Load() != 1 || readErr != nil || !found || after != requested {
		t.Fatalf("failed actual shutdown gained acknowledgement or lost its failure: starts=%d found=%t record=%+v err=%v readErr=%v", starts.Load(), found, after, err, readErr)
	}
}

func TestUpgradeShutdownAcknowledgmentPublicationFaultRemainsHard(t *testing.T) {
	for _, committed := range []bool{false, true} {
		name := "before_commit"
		if committed {
			name = "after_commit"
		}
		t.Run(name, func(t *testing.T) { testShutdownAcknowledgmentPublicationFault(t, committed) })
	}
}

func testShutdownAcknowledgmentPublicationFault(t *testing.T, committed bool) {
	t.Helper()
	f, commands := newShutdownAcknowledgmentFixture(t)
	if _, err := f.advance(t); err != nil {
		t.Fatal(err)
	}
	original := f.options.PrivateGenerationGuard
	fault := errors.New("acknowledgement publication fault")
	f.options.PrivateGenerationGuard = generationGuardFunc(func(ctx context.Context, root string, commit func() error) error {
		if commands.completed.Load() == 1 {
			current, found, err := migrationjournal.Read(f.stored.base)
			if err != nil {
				return err
			}
			if found && current.LegacyShutdownRequested && !current.LegacyShutdownDispatched {
				if committed {
					return errors.Join(original.GuardPrivateGenerationCommit(ctx, root, commit), fault)
				}
				return fault
			}
		}
		return original.GuardPrivateGenerationCommit(ctx, root, commit)
	})
	_, err := completeNativeUpgrade(t, f.pin, f.accepted.OperationID, f.options, func(context.Context) (string, string, error) {
		return f.currentClient, f.currentDaemon, nil
	})
	assertShutdownAcknowledgmentPublicationWinner(t, f, commands, committed, fault, err)
	if committed {
		f.options.PrivateGenerationGuard = original
		fixturefiles.WriteBytes(t, filepath.Join(f.stored.base, "ready"), nil)
		observed, retryErr := completeNativeUpgrade(t, f.pin, f.accepted.OperationID, f.options, func(context.Context) (string, string, error) {
			t.Error("acknowledgement winner reselected target")
			return "", "", protocol.ErrConfiguration
		})
		assertShutdownAcknowledgmentPending(t, f, observed, retryErr)
		if commands.starts.Load() != 1 {
			t.Error("committed acknowledgement was resent after its publication fault")
		}
	}
}

func assertShutdownAcknowledgmentPublicationWinner(t *testing.T, f *upgradeAliasReplayFixture, commands *shutdownAcknowledgmentCommands, committed bool, fault, cause error) {
	t.Helper()
	after, found, readErr := migrationjournal.Read(f.stored.base)
	if !errors.Is(cause, fault) || readErr != nil || !found || after.LegacyShutdownAcknowledged != committed || after.LegacyShutdownDispatched != committed ||
		after.LegacyStopped || after.UpgradeGeneration.AcceptedStart || commands.starts.Load() != 1 || commands.exit.Load() != 0 {
		t.Fatalf("publication fault lost hard cause, canonical winner or closure fence: committed=%t starts=%d found=%t record=%+v err=%v readErr=%v", committed, commands.starts.Load(), found, after, cause, readErr)
	}
}
