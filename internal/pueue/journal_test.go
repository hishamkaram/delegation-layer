package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	migrationrecord "github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/provision"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestVerifyPrivateMigrationEndpointFailsClosedWithoutLogicalPredecessor(t *testing.T) {
	fixture := supervisorfixture.New(t)
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout}
	bindPrivateSetupForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath, options)
	if err := os.Remove(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "ready")); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.RemovePID(t, fixture.StateRoot)
	if err := os.Remove(identityrecord.BindingPath(fixture.StateRoot)); err != nil {
		t.Fatal(err)
	}
	currentDaemon := filepath.Join(filepath.Dir(fixture.StateRoot), "current-pueued")
	supervisorfixture.WriteExecutable(t, currentDaemon, supervisorfixture.Daemon+"\n# current bundle\n")

	var current *Client
	err := WithBootstrapLock(context.Background(), fixture.StateRoot, func() error {
		var prepareErr error
		current, prepareErr = PreparePrivateForMigrationWithLock(context.Background(), fixture.ClientPath, currentDaemon, fixture.StateRoot, options)
		if prepareErr != nil {
			return prepareErr
		}
		defer func() {
			if closeErr := current.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}()
		return current.VerifyPrivateMigrationEndpoint(context.Background(), fixture.StateRoot)
	})
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("unreachable endpoint with persisted identity was accepted: %v", err)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestVerifyPrivateMigrationEndpointAllowsStoppedMatchingSupervisor(t *testing.T) {
	fixture := supervisorfixture.New(t)
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout}
	bindPrivateSetupForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath, options)
	if err := os.Remove(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "ready")); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.RemovePID(t, fixture.StateRoot)

	var current *Client
	err := WithBootstrapLock(context.Background(), fixture.StateRoot, func() error {
		var prepareErr error
		current, prepareErr = PreparePrivateForMigrationWithLock(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options)
		if prepareErr != nil {
			return prepareErr
		}
		defer func() {
			if closeErr := current.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}()
		if err := current.VerifyPrivateMigrationEndpoint(context.Background(), fixture.StateRoot); err != nil {
			return err
		}
		return current.StartPrivate(context.Background(), fixture.StateRoot)
	})
	if err != nil {
		t.Fatalf("stopped supervisor with matching identity was not restartable: %v", err)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 2)
}

func TestVerifyPrivateMigrationEndpointFailsClosedWithoutIdentity(t *testing.T) {
	fixture := supervisorfixture.New(t)
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout}
	if _, err := BindPrivate(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "ready")); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.RemovePID(t, fixture.StateRoot)
	if err := os.Remove(identityrecord.DaemonPath(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory))); err != nil {
		t.Fatal(err)
	}

	var current *Client
	err := WithBootstrapLock(context.Background(), fixture.StateRoot, func() error {
		var prepareErr error
		current, prepareErr = PreparePrivateForMigrationWithLock(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options)
		if prepareErr != nil {
			return prepareErr
		}
		defer func() {
			if closeErr := current.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}()
		return current.VerifyPrivateMigrationEndpoint(context.Background(), fixture.StateRoot)
	})
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("unreachable endpoint without persisted identity was accepted: %v", err)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestPendingPrivateMigrationJournalResumesAfterShutdown(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	clientPath := filepath.Join(base, "pueue")
	oldDaemonPath := filepath.Join(base, "old-pueued")
	currentDaemonPath := filepath.Join(base, "current-pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, oldDaemonPath, supervisorfixture.Daemon)
	supervisorfixture.WriteExecutable(t, currentDaemonPath, supervisorfixture.Daemon+"\n# current bundle\n")
	options := privateMigrationTestOptions(stateRoot, privateTestObservationTimeout)
	first := bindPrivateSetupForTest(t, stateRoot, clientPath, oldDaemonPath, options)
	ownPrivateMigrationTestClient(t, first)
	options = first.options
	current := preparePrivateCandidateForTest(t, stateRoot, clientPath, currentDaemonPath, options)
	pending := migrationrecord.Record{
		SchemaVersion: task.SchemaVersion,
		Legacy:        migrationrecord.ForBinding(first.Binding()),
		Successor:     migrationrecord.ForBinding(current.Binding()),
	}
	if err := first.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := first.WaitUnavailable(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := publishPrivateMigrationRecord(filepath.Dir(current.Binding().ConfigPath), pending.Legacy, pending.Successor); err != nil {
		t.Fatal(err)
	}

	if err := WithBootstrapLock(context.Background(), stateRoot, func() error {
		return current.MigratePrivateSupervisorWithLock(context.Background(), stateRoot)
	}); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.AssertPair(t, stateRoot, currentDaemonPath)
	assertRecoveredPrivateMigrationPredecessor(t, stateRoot, first.Binding())
	if _, err := os.Stat(migrationjournal.Path(filepath.Dir(current.Binding().ConfigPath))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("completed pending migration journal remained: %v", err)
	}
	supervisorfixture.AssertStarts(t, stateRoot, 3)
}

func TestPendingPrivateMigrationCompletesAfterSuccessorLaunchBeforeIdentityPublication(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	clientPath := filepath.Join(base, "pueue")
	legacyDaemonPath := filepath.Join(base, "legacy-pueued")
	successorDaemonPath := filepath.Join(base, "successor-pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, legacyDaemonPath, supervisorfixture.Daemon)
	supervisorfixture.WriteExecutable(t, successorDaemonPath, supervisorfixture.Daemon+"\n# successor\n")
	options := privateMigrationTestOptions(stateRoot, DefaultObservationTimeout)
	legacy := bindPrivateSetupForTest(t, stateRoot, clientPath, legacyDaemonPath, options)
	ownPrivateMigrationTestClient(t, legacy)
	options = legacy.options
	successor := preparePrivateCandidateForTest(t, stateRoot, clientPath, successorDaemonPath, options)
	pid, present, err := legacy.privateDaemonPID()
	if err != nil || !present {
		t.Fatalf("predecessor PID: %v, present=%v", err, present)
	}
	if err = legacy.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = legacy.WaitUnavailableWithPID(context.Background(), pid); err != nil {
		t.Fatal(err)
	}
	pending := migrationrecord.Record{
		SchemaVersion: task.SchemaVersion,
		Legacy:        migrationrecord.ForBinding(legacy.Binding()),
		Successor:     migrationrecord.ForBinding(successor.Binding()),
		LegacyPID:     pid,
		LegacyStopped: true,
	}
	data, err := migrationjournal.Marshal(pending)
	if err != nil {
		t.Fatal(err)
	}
	basePath := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err = recordfile.Publish(basePath, migrationjournal.Path(basePath), data); err != nil {
		t.Fatal(err)
	}

	if err = startDaemon(context.Background(), stateRoot, successor.runtimeBinding.DaemonExecutable, successor.runtimeBinding.ConfigPath, basePath, options); err != nil {
		t.Fatal(err)
	}
	if err = waitReady(context.Background(), successor, options.ObservationTimeout); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.AssertPair(t, stateRoot, legacyDaemonPath)

	if err = WithBootstrapLock(context.Background(), stateRoot, func() error {
		return successor.MigratePrivateSupervisorWithLock(context.Background(), stateRoot)
	}); err != nil {
		t.Fatalf("successor launch was not reconciled from the migration phase: %v", err)
	}
	supervisorfixture.AssertPair(t, stateRoot, successorDaemonPath)
	assertRecoveredPrivateMigrationPredecessor(t, stateRoot, legacy.Binding())
	supervisorfixture.AssertStarts(t, stateRoot, 2)
	if _, err = os.Stat(migrationjournal.Path(basePath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("completed successor launch migration journal remained: %v", err)
	}
}

func TestPendingPrivateMigrationKeepsAcceptedTargetAfterSecondInstallationUpgrade(t *testing.T) {
	root, bindings := generationfixture.New(t)
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	legacy, first, second := bindings["A"], bindings["B"], bindings["C"]
	pending := migrationrecord.Record{SchemaVersion: task.SchemaVersion, Legacy: migrationrecord.ForBinding(legacy), Successor: migrationrecord.ForBinding(first)}
	if err := publishPrivateMigrationState(base, pending); err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Tree(t, root)
	client := &Client{binding: second, runtimeBinding: second}
	err := client.resumeValidatedPreparedPrivateMigration(t.Context(), root, base, legacy, true, pending.Legacy, true, migrationrecord.ForBinding(second), migrationrecord.ForBinding(second), pending)
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("new installation silently selected instead of accepted target: %v", err)
	}
	if after := fixturefiles.Tree(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("new installation changed accepted journal")
	}
}

func TestPendingPrivateMigrationSelectsInstalledTargetBeforeShutdown(t *testing.T) {
	// The production store owns durable root and generation records. Bootstrap
	// EX serializes migration; its generation guard owns every publication.
	store := rootfixture.Store(t, testsupport.CanonicalTemp(t))
	stateRoot := store.Root
	base := filepath.Dir(stateRoot)
	legacyClient, legacyDaemon := supervisorfixture.InstallPair(t, filepath.Join(base, "predecessor"))
	preparedInstallation := filepath.Join(base, "prepared")
	preparedClient, preparedDaemon := supervisorfixture.InstallPair(t, preparedInstallation)
	selectedClient, selectedDaemon := supervisorfixture.InstallPair(t, filepath.Join(base, "selected"))
	options := privateMigrationTestOptions(stateRoot, privateTestObservationTimeout)
	waitOwner, _ := ownPrivateRecoveryDaemonWaits(t, stateRoot)
	options.DaemonWaitOwner = waitOwner
	legacy := bindPrivateSetupForTest(t, stateRoot, legacyClient, legacyDaemon, options)
	ownPrivateMigrationTestClient(t, legacy)
	options = legacy.options
	prepared := preparePrivateCandidateForTest(t, stateRoot, preparedClient, preparedDaemon, options)
	pending := migrationrecord.Record{
		SchemaVersion: task.SchemaVersion,
		Legacy:        migrationrecord.ForBinding(legacy.Binding()),
		Successor:     migrationrecord.ForBinding(prepared.Binding()),
	}
	privateBase := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		return publishPrivateMigrationStateContext(ctx, privateBase, pending, options.PrivateGenerationGuard)
	}); err != nil {
		t.Fatal(err)
	}
	if err := prepared.Close(); err != nil {
		t.Fatal(err)
	}
	fixturefiles.Remove(t, preparedInstallation)
	selected := preparePrivateCandidateForTest(t, stateRoot, selectedClient, selectedDaemon, options)
	assertPreparedPrivateMigrationBeforeShutdown(t, privateBase, pending)
	if err := WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		return selected.MigratePrivateSupervisorWithLock(ctx, stateRoot)
	}); err != nil {
		t.Fatalf("ordinary migration rejected the current installed target before predecessor shutdown: %v", err)
	}
	supervisorfixture.AssertBinding(t, stateRoot, selected.Binding())
	assertRecoveredPrivateMigrationPredecessor(t, stateRoot, legacy.Binding())
	supervisorfixture.AssertStarts(t, stateRoot, 2)
}

func assertPreparedPrivateMigrationBeforeShutdown(t *testing.T, base string, want migrationrecord.Record) {
	t.Helper()
	pending, found, err := migrationjournal.Read(base)
	if err != nil || !found || pending != want {
		t.Fatalf("prepared proposal changed before migration: found=%t pending=%+v err=%v", found, pending, err)
	}
	if pending.LegacyShutdownRequested || pending.LegacyShutdownDispatched || pending.LegacyStopped {
		t.Fatal("prepared proposal already crossed predecessor shutdown")
	}
}

func TestPrivateSupervisorGenerationMatchesPublishedMigrationHistory(t *testing.T) {
	fixture := supervisorfixture.New(t)
	current := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	base := current.Binding()
	first := base
	first.ConfigDigest = taskdigest.ComputeSHA256([]byte("first-config"))
	first.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("first-resolved"))
	first.Endpoint = "unix:" + filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "first.sock")
	second := first
	second.ConfigDigest = taskdigest.ComputeSHA256([]byte("second-config"))
	second.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("second-resolved"))
	second.Endpoint = "unix:" + filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "second.sock")
	third := second
	third.ConfigDigest = taskdigest.ComputeSHA256([]byte("third-config"))
	third.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("third-resolved"))
	third.Endpoint = "unix:" + filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "third.sock")
	basePath := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	for _, migration := range []migrationrecord.Record{
		{
			SchemaVersion: task.SchemaVersion,
			Legacy:        migrationrecord.ForBinding(first),
			Successor:     migrationrecord.ForBinding(second),
			LegacyPID:     101,
			LegacyStopped: true,
		},
		{
			SchemaVersion: task.SchemaVersion,
			Legacy:        migrationrecord.ForBinding(second),
			Successor:     migrationrecord.ForBinding(third),
			LegacyPID:     102,
			LegacyStopped: true,
		},
	} {
		if err := appendPrivateMigrationHistory(basePath, migration); err != nil {
			t.Fatal(err)
		}
	}

	for name, binding := range map[string]supervisorref.SupervisorRef{
		"first predecessor":  first,
		"second predecessor": second,
		"latest successor":   third,
	} {
		t.Run(name, func(t *testing.T) {
			matched, err := generationhistory.Matches(fixture.StateRoot, binding)
			if err != nil {
				t.Fatal(err)
			}
			if !matched {
				t.Fatalf("published migration history did not match %+v", binding)
			}
		})
	}
	unrelated := third
	unrelated.Endpoint = "unix:" + filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "unrelated.sock")
	matched, err := generationhistory.Matches(fixture.StateRoot, unrelated)
	if err != nil {
		t.Fatal(err)
	}
	if matched {
		t.Fatal("unpublished supervisor generation matched migration history")
	}
}

func TestMigratePrivateKeepsRecoveryAliasUntilSuccessorReady(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	clientPath := filepath.Join(base, "pueue")
	oldDaemonPath := filepath.Join(base, "old-pueued")
	currentDaemonPath := filepath.Join(base, "current-pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, oldDaemonPath, supervisorfixture.Daemon)
	supervisorfixture.WriteExecutable(t, currentDaemonPath, "#!/bin/sh\nexit 0\n")
	options := privateMigrationTestOptions(stateRoot, 100*time.Millisecond)
	legacy := bindPrivateSetupForTest(t, stateRoot, clientPath, oldDaemonPath, options)
	current := preparePrivateCandidateForTest(t, stateRoot, clientPath, currentDaemonPath, options)
	if err := legacy.PersistPrivateRecoveryBinding(stateRoot); err != nil {
		t.Fatal(err)
	}
	if err := current.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := current.WaitUnavailable(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := publishPrivateDaemonIdentity(filepath.Dir(current.Binding().ConfigPath), current.Binding()); err != nil {
		t.Fatal(err)
	}

	tryMigration := func() error {
		// The successor never becomes ready, so this always lasts until its
		// deadline. A slow host can only end it earlier with the same refusal.
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		return WithBootstrapLock(ctx, stateRoot, func() error {
			return current.MigratePrivateSupervisorWithLock(ctx, stateRoot)
		})
	}
	if err := tryMigration(); err == nil {
		t.Fatal("migration accepted an unavailable successor")
	}
	if _, err := os.Stat(recoverybinding.RecordPath(stateRoot)); err != nil {
		t.Fatalf("recovery alias was removed before successor readiness: %v", err)
	}

	legacyIdentity := migrationrecord.ForBinding(legacy.Binding())
	successorIdentity := migrationrecord.ForBinding(current.Binding())
	if err := publishPrivateMigrationRecord(filepath.Dir(current.Binding().ConfigPath), legacyIdentity, successorIdentity); err != nil {
		t.Fatal(err)
	}
	if err := tryMigration(); err == nil {
		t.Fatal("pending migration accepted an unavailable successor")
	}
	if _, err := os.Stat(recoverybinding.RecordPath(stateRoot)); err != nil {
		t.Fatalf("recovery alias was removed while pending successor was unavailable: %v", err)
	}
}

func TestPrivateSupervisorMigrationPendingReadsValidatedJournal(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	if err := provision.Base(filepath.Join(stateRoot, privatepath.SupervisorDirectory)); err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(base, "legacy-pueued")
	successorPath := filepath.Join(base, "successor-pueued")
	supervisorfixture.WriteExecutable(t, legacyPath, supervisorfixture.Daemon)
	supervisorfixture.WriteExecutable(t, successorPath, supervisorfixture.Daemon+"\n# successor\n")
	legacyBinding := testsupport.ValidBinding()
	legacyBinding.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	legacyBinding.ClientSHA256 = ""
	legacyBinding.ConfigPath = supervisorroot.ConfigPath(stateRoot)
	legacyBinding.DaemonExecutable = legacyPath
	legacy := migrationrecord.ForBinding(legacyBinding)
	successor := legacy
	successor.Executable = successorPath
	if err := publishPrivateMigrationRecord(filepath.Join(stateRoot, privatepath.SupervisorDirectory), legacy, successor); err != nil {
		t.Fatal(err)
	}
	pending, err := generationhistory.Pending(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if !pending {
		t.Fatal("validated private migration journal was not reported as pending")
	}
	if err := os.WriteFile(migrationjournal.Path(filepath.Join(stateRoot, privatepath.SupervisorDirectory)), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := generationhistory.Pending(stateRoot); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("malformed private migration journal was accepted: %v", err)
	}
}

func TestMigratePrivateSupervisorWithLockRefusesActiveWork(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	clientPath := filepath.Join(base, "pueue")
	oldDaemonPath := filepath.Join(base, "old-pueued")
	currentDaemonPath := filepath.Join(base, "current-pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, oldDaemonPath, supervisorfixture.Daemon)
	supervisorfixture.WriteExecutable(t, currentDaemonPath, supervisorfixture.Daemon+"\n# current bundle\n")
	options := privateMigrationTestOptions(stateRoot, DefaultObservationTimeout)
	options.DaemonWaitOwner, _ = ownPrivateRecoveryDaemonWaits(t, stateRoot)
	legacy := bindPrivateSetupForTest(t, stateRoot, clientPath, oldDaemonPath, options)
	ownPrivateMigrationTestClient(t, legacy)
	current := preparePrivateCandidateForTest(t, stateRoot, clientPath, currentDaemonPath, legacy.options)
	privateBase := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	status := queuefixture.StatusPayload(t, map[string]any{
		"7": queuefixture.StatusJob(7, "delegate:active", map[string]any{"Running": map[string]any{"enqueued_at": queuefixture.StatusTime, "start": queuefixture.StatusTime}}),
	}, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}})
	if writeErr := os.WriteFile(filepath.Join(privateBase, "test-status.json"), status, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	err := WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		return current.MigratePrivateSupervisorWithLock(ctx, stateRoot)
	})
	if !errors.Is(err, ErrPrivateSupervisorMigrationBusy) {
		t.Fatalf("active private work was not preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(privateBase, "ready")); err != nil {
		t.Fatalf("active legacy supervisor was stopped: %v", err)
	}
	if _, err := os.Stat(recoverybinding.RecordPath(stateRoot)); err != nil {
		t.Fatalf("active migration did not retain recovery record: %v", err)
	}
	if got := supervisorfixture.ReadIdentity(t, stateRoot); got.Executable != supervisorfixture.CanonicalExecutable(t, oldDaemonPath) {
		t.Fatalf("active migration replaced legacy identity: %+v", got)
	}
}

func publishPrivateMigrationRecord(base string, legacy, successor migrationrecord.DaemonIdentity) error {
	record := migrationrecord.Record{SchemaVersion: task.SchemaVersion, Legacy: legacy, Successor: successor}
	return publishPrivateMigrationState(base, record)
}

func TestPreparedPrivateMigrationRetargetabilityRequiresReversibleProvenance(t *testing.T) {
	root, bindings := generationfixture.New(t)
	pending := migrationrecord.Record{SchemaVersion: task.SchemaVersion, Legacy: migrationrecord.ForBinding(bindings["A"]), Successor: migrationrecord.ForBinding(bindings["B"])}
	for _, name := range []string{"prepared", "requested", "dispatched", "stopped", "pid", "process-start", "missing-legacy-logical", "missing-successor-logical"} {
		t.Run(name, func(t *testing.T) {
			candidate := pending
			switch name {
			case "prepared":
			case "requested":
				candidate.LegacyShutdownRequested = true
			case "dispatched":
				candidate.LegacyShutdownDispatched = true
			case "stopped":
				candidate.LegacyStopped = true
			case "pid":
				candidate.LegacyPID = 123
			case "process-start":
				candidate.LegacyProcessStart = "prior-process"
			case "missing-legacy-logical":
				candidate.Legacy = migrationrecord.DaemonIdentity{ExecutableIdentity: pending.Legacy.ExecutableIdentity, Executable: pending.Legacy.Executable}
			case "missing-successor-logical":
				candidate.Successor = migrationrecord.DaemonIdentity{ExecutableIdentity: pending.Successor.ExecutableIdentity, Executable: pending.Successor.Executable}
			}
			if got := migrationrecord.Retargetable(candidate); got != (name == "prepared") {
				t.Fatalf("retargetable=%t for %s", got, name)
			}
		})
	}
	if err := publishPrivateMigrationState(filepath.Join(root, privatepath.SupervisorDirectory), pending); err != nil {
		t.Fatal(err)
	}
	if err := WithBootstrapLockContext(t.Context(), root, func(context.Context) error {
		retargetable, err := PrivateMigrationRetargetableWithLock(root)
		if err == nil && !retargetable {
			t.Fatal("public migration decision refused the reversible journal")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPreparedPrivateMigrationSuccessorReplacementIsCompareAndSwap(t *testing.T) {
	root, bindings := generationfixture.New(t)
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	pending := migrationrecord.Record{SchemaVersion: task.SchemaVersion, Legacy: migrationrecord.ForBinding(bindings["A"]), Successor: migrationrecord.ForBinding(bindings["B"])}
	if err := publishPrivateMigrationState(base, pending); err != nil {
		t.Fatal(err)
	}
	replacement := pending
	replacement.Successor = migrationrecord.ForBinding(bindings["C"])
	if err := replacePrivateMigrationRecord(base, pending, replacement); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("phase writer changed accepted identities: %v", err)
	}
	if err := replacePreparedPrivateMigrationSuccessor(base, pending, pending.Legacy); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("self-edge was accepted: %v", err)
	}
	if err := replacePreparedPrivateMigrationSuccessor(base, pending, replacement.Successor); err != nil {
		t.Fatal(err)
	}
	assertPreparedPrivateMigrationBeforeShutdown(t, base, replacement)
	if err := replacePreparedPrivateMigrationSuccessor(base, pending, pending.Successor); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("lost compare-and-swap replaced a different journal: %v", err)
	}
	assertPreparedPrivateMigrationBeforeShutdown(t, base, replacement)
}
