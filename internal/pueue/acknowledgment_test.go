package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/publicationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradediagnostic"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestRetriedUpgradeBeginReportsOnlyAnAcknowledgedFence(t *testing.T) {
	fixture, pin, accepted := upgradeJournalFixture(t, upgradestate.UpgradeOperationRequired)
	begin := func() (observed upgradestate.PrivateUpgradeObservation, beginErr error) {
		lockErr := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
			observed, beginErr = BeginPrivateUpgradeWithLock(ctx, pin, upgradestate.UpgradeOperationRequired, fixture.client.options)
			return nil
		})
		return observed, errors.Join(beginErr, lockErr)
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
	observed, err := begin()
	publicationfixture.AssertUnacknowledged(t, "retried upgrade begin", err)
	if observed != (upgradestate.PrivateUpgradeObservation{}) {
		t.Fatalf("unacknowledged drain fence was reported as accepted: %+v", observed)
	}
	unblock()
	if observed, err = begin(); err != nil || observed != accepted {
		t.Fatalf("acknowledged retry = %+v, %v; want the accepted fence %+v", observed, err, accepted)
	}
}

func TestRuntimeRestartActsOnlyOnAnAcknowledgedIntent(t *testing.T) {
	fixture, from := runtimeRestartJournalFixture(t)
	acceptRuntimeRestartTest(t, fixture, from)
	authorize := fixture.client.options.PrivateRuntimeRestartAuthorizer
	authorizations := 0
	fixture.client.options.PrivateRuntimeRestartAuthorizer = func(ctx context.Context, root string, reference restartstate.RuntimeRestartReference, binding supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
		authorizations++
		return authorize(ctx, root, reference, binding, jobs)
	}
	successor := runtimeRestartTestReference(t, fixture.root, 2)
	quiesce := func() (quiesceErr error) {
		lockErr := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
			_, quiesceErr = fixture.client.QuiesceForRuntimeRestart(ctx, fixture.root, from)
			return nil
		})
		return errors.Join(quiesceErr, lockErr)
	}
	intentPath := bootstraprecord.Path(fixture.root)
	before := fixturefiles.Read(t, intentPath)
	unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
	publicationfixture.AssertUnacknowledged(t, "runtime restart quiescence", quiesce())
	var startErr error
	lockErr := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		_, startErr = fixture.client.StartRuntimeRestartSuccessor(ctx, fixture.root, from, successor)
		return nil
	})
	publicationfixture.AssertUnacknowledged(t, "runtime restart successor start", errors.Join(startErr, lockErr))
	if authorizations != 0 {
		t.Fatalf("unacknowledged restart intent reached infrastructure authorization %d times", authorizations)
	}
	fixturefiles.AssertUnchanged(t, intentPath, before, true)
	unblock()
	if err := quiesce(); err != nil || authorizations != 1 {
		t.Fatalf("acknowledged restart intent did not reach its owner: authorizations=%d err=%v", authorizations, err)
	}
}

func TestPairRestartResumesOnlyOnAnAcknowledgedIntent(t *testing.T) {
	fixture, original, candidate := newPrivateReconciliationFixture(t)
	publishTestPairRestartIntent(t, fixture.StateRoot, original, candidate)
	before := snapshotPublishedPairRecords(t, fixture.StateRoot)
	unblock := publicationfixture.BlockDirectoryBarrier(t, filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory))
	outcome, err := reconcilePublishedTestAttempt(t, fixture, candidate)
	publicationfixture.AssertUnacknowledged(t, "pair restart resumption", err)
	if outcome != 0 {
		t.Fatalf("unacknowledged restart intent produced outcome %d", outcome)
	}
	unblock()
	before.assertUnchanged(t, fixture.StateRoot)
	if err = reconcilePrivateTestPair(t, fixture, candidate); err != nil {
		t.Fatalf("acknowledged restart intent was not resumed: %v", err)
	}
	published, found, err := bindingrecord.Read(fixture.StateRoot)
	if err != nil || !found || published != candidate {
		t.Fatalf("resumed pair restart published %+v found=%t err=%v, want %+v", published, found, err, candidate)
	}
}

func TestPrivateMigrationStopsPredecessorOnlyOnAnAcknowledgedJournal(t *testing.T) {
	fixture := supervisorfixture.New(t)
	options := privateMigrationTestOptions(fixture.StateRoot, 10*time.Second)
	legacy := bindPrivateSetupForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath, options)
	nextPath := filepath.Join(filepath.Dir(fixture.DaemonPath), "acknowledged-successor")
	supervisorfixture.WriteExecutable(t, nextPath, supervisorfixture.Daemon+"\n# successor\n")
	current := preparePrivateCandidateForTest(t, fixture.StateRoot, fixture.ClientPath, nextPath, options)
	base := filepath.Dir(current.Binding().ConfigPath)
	prepared := migration.Record{SchemaVersion: task.SchemaVersion, Legacy: migration.ForBinding(legacy.Binding()), Successor: migration.ForBinding(current.Binding())}
	if err := publishPrivateMigrationRecord(base, prepared.Legacy, prepared.Successor); err != nil {
		t.Fatal(err)
	}
	process, present, err := legacy.privateDaemonProcessIdentity()
	if err != nil || !present {
		t.Fatalf("predecessor process identity: present=%t err=%v", present, err)
	}
	// The journal already owns the shutdown request, so resumption dispatches
	// the stop without another journal write in front of it.
	requested := prepared
	requested.LegacyPID, requested.LegacyProcessStart = process.PID, process.StartToken
	requested.LegacyShutdownRequested = true
	if err = replacePrivateMigrationRecord(base, prepared, requested); err != nil {
		t.Fatal(err)
	}
	journal := fixturefiles.Read(t, migrationjournal.Path(base))
	migrate := func() error {
		ctx, cancel := context.WithTimeout(t.Context(), PrivateControlTimeout(options))
		defer cancel()
		return WithBootstrapLock(ctx, fixture.StateRoot, func() error { return current.MigratePrivateSupervisorWithLock(ctx, fixture.StateRoot) })
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, base)
	err = migrate()
	unblock()
	publicationfixture.AssertUnacknowledged(t, "private migration resumption", err)
	if absent, observeErr := legacy.privateProcessUnavailable(process); observeErr != nil || absent {
		t.Fatalf("unacknowledged journal stopped the predecessor: absent=%t err=%v", absent, observeErr)
	}
	fixturefiles.AssertUnchanged(t, migrationjournal.Path(base), journal, true)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
	if err = migrate(); err != nil {
		t.Fatalf("acknowledged journal did not resume: %v", err)
	}
	supervisorfixture.AssertPair(t, fixture.StateRoot, nextPath)
	if _, found, loadErr := migrationjournal.Read(base); loadErr != nil || found {
		t.Fatalf("resumed migration retained its journal: found=%t err=%v", found, loadErr)
	}
}

func TestRecordedMigrationTargetAuthorizesOnlyAnAcknowledgedJournal(t *testing.T) {
	fixture := newGenerationGuardFixture(t)
	target := fixture.client.Binding()
	target.DaemonExecutable = fixture.record.Successor.Executable
	if migration.ForBinding(target) != fixture.record.Successor {
		t.Fatal("fixture target does not name the recorded successor")
	}
	if matches, err := PrivateMigrationTargetsWithLock(fixture.root, target); err != nil || matches {
		t.Fatalf("absent journal = %t, %v; want no match", matches, err)
	}
	if err := publishPrivateMigrationState(fixture.base, fixture.record); err != nil {
		t.Fatal(err)
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
	matches, err := PrivateMigrationTargetsWithLock(fixture.root, target)
	publicationfixture.AssertUnacknowledged(t, "recorded migration target match", err)
	if matches {
		t.Fatal("unacknowledged journal authorized its recorded target")
	}
	if matches, err = PrivateMigrationTargetsWithLock(fixture.root, fixture.client.Binding()); err != nil || matches {
		t.Fatalf("another target = %t, %v; a refusal grants nothing and needs no barrier", matches, err)
	}
	client, err := PrepareRecordedPrivateMigrationWithLock(t.Context(), fixture.root, target, fixture.client.options)
	if client != nil {
		t.Errorf("unacknowledged journal opened its target: %v", client.Close())
	}
	publicationfixture.AssertUnacknowledged(t, "recorded migration target preparation", err)
	unblock()
	if matches, err = PrivateMigrationTargetsWithLock(fixture.root, target); err != nil || !matches {
		t.Fatalf("acknowledged journal = %t, %v; want its recorded target", matches, err)
	}
}

func TestUpgradeSuccessorStartRequiresAnAcknowledgedAcceptance(t *testing.T) {
	fixture, pin, pending := upgradeMigrationStorageFixture(t)
	accepted := pending
	accepted.UpgradeGeneration.AcceptedStart = true
	err := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		if err := replacePrivateMigrationRecordContext(ctx, fixture.base, pending, accepted, fixture.client.options.PrivateGenerationGuard); err != nil {
			return err
		}
		scope := &privateUpgradeStart{root: pin, record: accepted}
		unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
		publicationfixture.AssertUnacknowledged(t, "upgrade successor start authorization", scope.authorizeStart(ctx, fixture.root))
		unblock()
		return scope.authorizeStart(ctx, fixture.root)
	})
	if err != nil {
		t.Fatalf("acknowledged acceptance did not authorize its start: %v", err)
	}
}

func TestMigrationEdgeAuthorizesOnlyAcknowledgedHistory(t *testing.T) {
	root, bindings := generationfixture.New(t)
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	generationfixture.SeedHistory(t, root, bindings, [][2]string{{"A", "B"}}, "B")
	edge := func(check func(context.Context, string, supervisorref.SupervisorRef, supervisorref.SupervisorRef) (bool, error), predecessor string) (granted bool, checkErr error) {
		ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
		defer cancel()
		lockErr := WithBootstrapLock(ctx, root, func() error {
			granted, checkErr = check(ctx, root, bindings[predecessor], bindings["B"])
			return nil
		})
		return granted, errors.Join(checkErr, lockErr)
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, base)
	for name, check := range map[string]func(context.Context, string, supervisorref.SupervisorRef, supervisorref.SupervisorRef) (bool, error){
		"published": generationhistory.EdgePublishedWithLock,
		"complete":  generationhistory.EdgeCompleteWithLock,
	} {
		granted, err := edge(check, "A")
		publicationfixture.AssertUnacknowledged(t, "migration edge "+name, err)
		if granted {
			t.Fatalf("unacknowledged history authorized the %s edge", name)
		}
		if granted, err = edge(check, "X"); err != nil || granted {
			t.Fatalf("unrecorded %s edge = %t, %v; absence grants nothing and needs no barrier", name, granted, err)
		}
	}
	unblock()
	if granted, err := edge(generationhistory.EdgePublishedWithLock, "A"); err != nil || !granted {
		t.Fatalf("acknowledged published edge = %t, %v", granted, err)
	}
	if granted, err := edge(generationhistory.EdgeCompleteWithLock, "A"); err != nil || !granted {
		t.Fatalf("acknowledged complete edge = %t, %v", granted, err)
	}
}

func TestCompletedMigrationKeepsItsJournalUntilHistoryIsAcknowledged(t *testing.T) {
	fixture, _ := runtimeRestartJournalFixture(t)
	record := completedGenerationGuardRecord(fixture)
	if err := publishPrivateMigrationState(fixture.base, record); err != nil {
		t.Fatal(err)
	}
	if err := appendPrivateMigrationHistory(fixture.base, record); err != nil {
		t.Fatal(err)
	}
	if recorded, err := migrationhistory.CompletionRecorded(fixture.root, fixture.base, fixture.client.Binding(), record); err != nil || !recorded {
		t.Fatalf("fixture is not a recorded completion: recorded=%t err=%v", recorded, err)
	}
	journalPath := migrationjournal.Path(fixture.base)
	journal := fixturefiles.Read(t, journalPath)
	unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
	err := fixture.client.commitPrivateMigrationCompletion(t.Context(), fixture.root, fixture.base, record)
	unblock()
	publicationfixture.AssertUnacknowledged(t, "completed migration cleanup", err)
	fixturefiles.AssertUnchanged(t, journalPath, journal, true)
	if err = fixture.client.commitPrivateMigrationCompletion(t.Context(), fixture.root, fixture.base, record); err != nil {
		t.Fatal(err)
	}
	fixturefiles.AssertUnchanged(t, journalPath, nil, false)
}

func TestRecordedUpgradeKeepsItsFenceUntilHistoryIsAcknowledged(t *testing.T) {
	fixture, pin, pending := upgradeMigrationStorageFixture(t)
	completed := pending
	completed.UpgradeGeneration.AcceptedStart = true
	completed.UpgradeGeneration.SuccessorBootID = completed.UpgradeGeneration.LegacyBootID
	completed.UpgradeGeneration.SuccessorPID = 124
	completed.UpgradeGeneration.SuccessorProcessStart = "new-native-start"
	completed.UpgradeGeneration.Completed = true
	complete := func(ctx context.Context) (upgradestate.PrivateUpgradeObservation, error) {
		options := fixture.client.options
		options.DaemonWaitOwner = &upgradeNativeWaitOwner{}
		client, observed, err := CompletePrivateUpgradeWithLock(ctx, pin, completed.UpgradeGeneration.OperationID, func(context.Context) (string, string, error) {
			t.Error("recorded completion reselected its target")
			return "", "", protocol.ErrConfiguration
		}, options)
		if client != nil {
			err = errors.Join(err, client.Close())
		}
		return observed, err
	}
	fencePath := bootstraprecord.Path(fixture.root)
	err := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		if err := replacePrivateMigrationRecordContext(ctx, fixture.base, pending, completed, fixture.client.options.PrivateGenerationGuard); err != nil {
			return err
		}
		if err := stageUpgradePublicationInterruption(fixture.root, fixture.base, completed, "migration_removed"); err != nil {
			return err
		}
		fence := fixturefiles.Read(t, fencePath)
		unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
		observed, completeErr := complete(ctx)
		unblock()
		publicationfixture.AssertUnacknowledged(t, "recorded upgrade cleanup", completeErr)
		if observed.Completed {
			t.Error("unacknowledged history reported the upgrade completed")
		}
		fixturefiles.AssertUnchanged(t, fencePath, fence, true)
		observed, completeErr = complete(ctx)
		if completeErr == nil && !observed.Completed {
			t.Error("acknowledged history did not complete the upgrade")
		}
		return completeErr
	})
	if err != nil {
		t.Fatal(err)
	}
	fixturefiles.AssertUnchanged(t, fencePath, nil, false)
}

func TestRetriedHistoryAppendAcknowledgesTheVisibleEdge(t *testing.T) {
	root, bindings := generationfixture.New(t)
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	record := migration.Record{
		SchemaVersion: task.SchemaVersion, Legacy: migration.ForBinding(bindings["A"]),
		Successor: migration.ForBinding(bindings["B"]), LegacyPID: 101, LegacyStopped: true,
	}
	if err := appendPrivateMigrationHistory(base, record); err != nil {
		t.Fatal(err)
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, base)
	err := appendPrivateMigrationHistory(base, record)
	unblock()
	publicationfixture.AssertUnacknowledged(t, "retried history append", err)
	if err = appendPrivateMigrationHistory(base, record); err != nil {
		t.Fatal(err)
	}
	history, found, err := migrationhistory.Read(base)
	if err != nil || !found || len(history.Migrations) != 1 || history.Migrations[0] != record {
		t.Fatalf("retried append changed history: found=%t history=%+v err=%v", found, history, err)
	}
}

func TestIdentityPublicationReplayAcknowledgesItsPendingBody(t *testing.T) {
	root, bindings := generationfixture.New(t)
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	generationfixture.SeedHistory(t, root, bindings, [][2]string{{"A", "B"}}, "B")
	generationfixture.Block(t, root, bindings, "identity publication")
	bindingPath := identityrecord.BindingPath(root)
	binding := fixturefiles.Read(t, bindingPath)
	unblock := publicationfixture.BlockDirectoryBarrier(t, base)
	replayed, err := recoverPrivateIdentityPublication(root)
	unblock()
	publicationfixture.AssertUnacknowledged(t, "identity publication replay", err)
	if replayed {
		t.Fatal("unacknowledged publication body was reported as replayed")
	}
	fixturefiles.AssertUnchanged(t, bindingPath, binding, true)
	if replayed, err = recoverPrivateIdentityPublication(root); err != nil || !replayed {
		t.Fatalf("acknowledged publication body = %t, %v; want replay", replayed, err)
	}
}

// Passive observers report what is visible and grant nothing. A barrier here
// would refuse a status or collect read on a directory fault and add a fsync to
// every observation; with the barrier unavailable any attempt fails the read.
func TestPassivePrivateObserversNeverBarrierTheDirectory(t *testing.T) {
	t.Run("upgrade and migration", testPassiveUpgradeAndMigrationObservers)
	t.Run("runtime restart", testPassiveRuntimeRestartObservers)
}

func testPassiveUpgradeAndMigrationObservers(t *testing.T) {
	fixture, pin, pending := upgradeMigrationStorageFixture(t)
	history := migration.Record{
		SchemaVersion: task.SchemaVersion, Legacy: pending.Successor, Successor: pending.Legacy, LegacyPID: 99, LegacyStopped: true,
	}
	if err := appendPrivateMigrationHistory(fixture.base, history); err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Tree(t, fixture.root)
	unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
	assertPassiveUpgradeObservers(t, fixture, pin, pending)
	if pendingMigration, err := generationhistory.Pending(fixture.root); err != nil || !pendingMigration {
		t.Fatalf("migration pending = %t, %v", pendingMigration, err)
	}
	if phase, found, err := generationhistory.ObservePrivateMigrationPhase(fixture.root); err != nil || !found || phase != generationhistory.PrivateMigrationPredecessorStopped {
		t.Fatalf("migration phase = %q, %t, %v", phase, found, err)
	}
	if binding, found, err := bindingrecord.Read(fixture.root); err != nil || !found || binding != fixture.client.Binding() {
		t.Fatalf("published binding = %+v, %t, %v", binding, found, err)
	}
	if bootstrap, err := PrivateBootstrapPending(fixture.root); err != nil || !bootstrap {
		t.Fatalf("bootstrap pending = %t, %v", bootstrap, err)
	}
	if matches, err := generationhistory.Matches(fixture.root, pending.UpgradeGeneration.Target); err != nil || !matches {
		t.Fatalf("history generation match = %t, %v", matches, err)
	}
	unblock()
	assertPassivePrivateStateUnchanged(t, fixture.root, before)
}

func testPassiveRuntimeRestartObservers(t *testing.T) {
	fixture, from := runtimeRestartJournalFixture(t)
	acceptRuntimeRestartTest(t, fixture, from)
	before := fixturefiles.Tree(t, fixture.root)
	unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
	if observed, err := restartview.Observe(t.Context(), fixture.root, from); err != nil || observed.From != from || observed.Phase != restartstate.RuntimeRestartRequested {
		t.Fatalf("runtime restart observation = %+v, %v", observed, err)
	}
	if pending, err := restartview.Pending(t.Context(), fixture.root); err != nil || !pending {
		t.Fatalf("runtime restart pending = %t, %v", pending, err)
	}
	unblock()
	assertPassivePrivateStateUnchanged(t, fixture.root, before)
}

func assertPassiveUpgradeObservers(t *testing.T, fixture generationGuardFixture, pin taskdir.RootPin, pending migration.Record) {
	t.Helper()
	operation := pending.UpgradeGeneration.OperationID
	for _, op := range []upgradestate.UpgradeOperationID{"", operation} {
		if observed, found, err := upgradeview.Observe(t.Context(), pin, op); err != nil || !found || observed.OperationID != operation || observed.Phase != upgradestate.UpgradeMigrating {
			t.Fatalf("upgrade observation for %q = %+v, %t, %v", op, observed, found, err)
		}
	}
	err := WithExistingBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		_, stage, stageErr := ObservePrivateUpgradeStartStageWithLock(ctx, pin, operation)
		if stageErr == nil && stage != upgradediagnostic.TargetPrepared {
			t.Errorf("upgrade start stage = %q", stage)
		}
		return stageErr
	})
	if err != nil {
		t.Fatalf("upgrade start stage observation: %v", err)
	}
}

// Record contents are compared; the test-owned permission fault touched only
// the directory's own metadata.
func assertPassivePrivateStateUnchanged(t *testing.T, root string, before map[string]fixturefiles.File) {
	t.Helper()
	after := fixturefiles.Tree(t, root)
	if len(after) != len(before) {
		t.Fatalf("passive observation changed the record set: before=%d after=%d", len(before), len(after))
	}
	for path, want := range before {
		got, present := after[path]
		if !present || got.Contents != want.Contents {
			t.Fatalf("passive observation changed %s", path)
		}
	}
}

// Queue and group mutations follow from the published generation, so a
// generation whose records cannot be acknowledged authorizes neither.
func TestPrivateMutationRequiresAnAcknowledgedGeneration(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	configured := filepath.Join(base, "parallel-unlimited")
	configure := func() (configureErr error) {
		lockErr := WithBootstrapLock(t.Context(), fixture.StateRoot, func() error {
			_, configureErr = client.SetPrivateDefaultParallelTasksWithBootstrapLock(t.Context(), fixture.StateRoot, 0)
			return nil
		})
		return errors.Join(configureErr, lockErr)
	}
	unblock := publicationfixture.BlockDirectoryBarrier(t, base)
	publicationfixture.AssertUnacknowledged(t, "default-group parallelism change", configure())
	if err := client.authorizePrivateMutationWithLock(fixture.StateRoot); !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("queued command replacement gate on an unacknowledged generation = %v", err)
	}
	unblock()
	fixturefiles.AssertUnchanged(t, configured, nil, false)
	if err := configure(); err != nil {
		t.Fatalf("acknowledged generation refused its parallelism change: %v", err)
	}
	if _, err := os.Stat(configured); err != nil {
		t.Fatalf("acknowledged parallelism change did not reach the supervisor: %v", err)
	}
}

// A caller that removes or migrates a queue row on a generation match takes
// the proven answer; a report reads the same records and issues no barrier.
func TestGenerationMatchIsProvenOnlyForAnActingCaller(t *testing.T) {
	root, bindings := generationfixture.New(t)
	generationfixture.SeedHistory(t, root, bindings, [][2]string{{"A", "B"}}, "B")
	unblock := publicationfixture.BlockDirectoryBarrier(t, filepath.Join(root, privatepath.SupervisorDirectory))
	for _, generation := range []string{"A", "B"} {
		matches, err := generationhistory.ProveMatches(root, bindings[generation])
		publicationfixture.AssertUnacknowledged(t, "generation "+generation+" match", err)
		if matches {
			t.Fatalf("unacknowledged generation %s was reported as matching", generation)
		}
		if matches, err = generationhistory.Matches(root, bindings[generation]); err != nil || !matches {
			t.Fatalf("report of generation %s = %t, %v; a report needs no barrier", generation, matches, err)
		}
	}
	if matches, err := generationhistory.ProveMatches(root, bindings["X"]); err != nil || matches {
		t.Fatalf("unrecorded generation = %t, %v; no match grants nothing and needs no barrier", matches, err)
	}
	unblock()
	for _, generation := range []string{"A", "B"} {
		if matches, err := generationhistory.ProveMatches(root, bindings[generation]); err != nil || !matches {
			t.Fatalf("acknowledged generation %s = %t, %v", generation, matches, err)
		}
	}
}

// A restart whose ready record was renamed but never barriered must not admit
// work: a crash would return it to the accepted handoff, which then waits for
// a quiescence the admitted work prevents. The gate's proving entry refuses
// until the record is acknowledged, while the passive generation read and a
// gate that refuses on a pending handoff issue no barrier.
func TestSubmissionGateAdmitsOnlyOnAnAcknowledgedReadyRestart(t *testing.T) {
	fixture, from := runtimeRestartJournalFixture(t)
	binding := fixture.client.Binding()
	gate := func(context.Context, supervisorref.SupervisorRef) (SubmissionAuthorization, error) {
		complete, err := generationhistory.Complete(fixture.root, binding)
		if err != nil {
			return SubmissionAuthorization{}, err
		}
		if !complete {
			return SubmissionAuthorization{}, ErrPrivateSupervisorSubmissionIncomplete
		}
		return SubmissionAuthorization{}, AcknowledgePrivateSubmissionAuthority(fixture.root)
	}
	ready := runtimeRestartCompletedRecord(t, fixture, from)
	accepted := ready
	accepted.Phase = restartstate.RuntimeRestartSuccessorAccepted
	writeRuntimeRestartFixtureRecord(t, fixture.root, bootstraprecord.Record{SchemaVersion: task.SchemaVersion, RuntimeRestart: &accepted})
	unblock := publicationfixture.BlockDirectoryBarrier(t, fixture.base)
	if _, err := fixture.client.checkSubmissionGate(t.Context(), gate); !errors.Is(err, restartstate.ErrPrivateRuntimeRestartPending) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("gate over a pending handoff = %v, want a refusal without a barrier", err)
	}
	writeRuntimeRestartFixtureRecord(t, fixture.root, bootstraprecord.Record{SchemaVersion: task.SchemaVersion, RuntimeRestart: &ready})
	if complete, err := generationhistory.Complete(fixture.root, binding); err != nil || !complete {
		t.Fatalf("report of the ready generation = %t, %v; a report needs no barrier", complete, err)
	}
	_, err := fixture.client.checkSubmissionGate(t.Context(), gate)
	publicationfixture.AssertUnacknowledged(t, "submission gate over a ready restart", err)
	unblock()
	if _, err = fixture.client.checkSubmissionGate(t.Context(), gate); err != nil {
		t.Fatalf("gate after the ready restart is acknowledged = %v", err)
	}
}
