package pueue

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/publicationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

type semanticallyChangedPrivateMigrationFixture struct {
	stateRoot    string
	configPath   string
	identityPath string
	legacy       *Client
	current      *Client
}

func TestMigratePrivateSupervisorRecoversMissingLogicalBindingFromLivePredecessor(t *testing.T) {
	for _, removeInstallation := range []bool{false, true} {
		name := "installed predecessor"
		if removeInstallation {
			name = "removed predecessor installation"
		}
		t.Run(name, func(t *testing.T) {
			assertMissingLogicalBindingMigration(t, removeInstallation)
		})
	}
}

func assertMissingLogicalBindingMigration(t *testing.T, removeInstallation bool) {
	t.Helper()
	base, stateRoot := rootfixture.Roots(t)
	oldInstallation := filepath.Join(base, "predecessor")
	oldClientPath, oldDaemonPath := supervisorfixture.InstallPair(t, oldInstallation)
	clientPath, currentDaemonPath := supervisorfixture.InstallPair(t, filepath.Join(base, "current"))
	options := privateMigrationTestOptions(stateRoot, privateTestObservationTimeout)
	waitOwner, joinDaemons := ownPrivateRecoveryDaemonWaits(t, stateRoot)
	options.DaemonWaitOwner = waitOwner
	legacy := bindPrivateSetupForTest(t, stateRoot, oldClientPath, oldDaemonPath, options)
	ownPrivateMigrationTestClient(t, legacy)
	options = legacy.options // Carry the actual daemon Wait owner into every launch.
	legacyBinding := legacy.Binding()
	legacyIdentity := supervisorfixture.ReadIdentity(t, stateRoot)
	if err := os.Remove(identityrecord.BindingPath(stateRoot)); err != nil {
		t.Fatal(err)
	}
	current := preparePrivateCandidateForTest(t, stateRoot, clientPath, currentDaemonPath, options)
	if removeInstallation {
		// Close joins the predecessor's control work before removing its CLI.
		if err := legacy.Close(); err != nil {
			t.Fatal(err)
		}
		joinDaemons()
		fixturefiles.Remove(t, oldInstallation)
	}
	if got := supervisorfixture.ReadIdentity(t, stateRoot); got != legacyIdentity {
		t.Fatal("candidate preparation changed the predecessor's persisted identity")
	}
	if err := WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		return current.MigratePrivateSupervisorWithLock(ctx, stateRoot)
	}); err != nil {
		t.Fatalf("migration did not recover missing logical binding: %v", err)
	}
	persisted, found, err := bindingrecord.Read(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if !found || !supervisorref.SameSupervisorIdentity(persisted, current.Binding()) {
		t.Fatalf("successor logical binding was not published: found=%t binding=%+v want=%+v", found, persisted, current.Binding())
	}
	assertRecoveredPrivateMigrationPredecessor(t, stateRoot, legacyBinding)
	supervisorfixture.AssertStarts(t, stateRoot, 2)
}

// The finite authored daemons publish readiness and exit. Retain their actual
// startDaemon Wait completions, including on assertion failure, before any
// owned installation or state path is removed.
func ownPrivateRecoveryDaemonWaits(t *testing.T, stateRoot string) (DaemonWaitOwner, func()) {
	t.Helper()
	var waits []<-chan struct{}
	join := func() {
		for _, done := range waits {
			<-done
		}
	}
	t.Cleanup(func() {
		join()
		// These markers belong to the finite authored fixture, whose actual
		// processes have now exited. They are not native termination evidence.
		supervisorfixture.RemoveDaemonState(t, stateRoot)
	})
	return daemonWaitOwnerFunc(func(_ string, _ int, done <-chan struct{}) error {
		waits = append(waits, done)
		return nil
	}), join
}

func ownPrivateMigrationTestClient(t *testing.T, client *Client) {
	t.Helper()
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
}

func assertRecoveredPrivateMigrationPredecessor(t *testing.T, stateRoot string, legacy supervisorref.SupervisorRef) {
	t.Helper()
	history, found, err := migrationhistory.Read(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	if err != nil || !found || len(history.Migrations) != 1 {
		t.Fatalf("recovered predecessor history: found=%t history=%+v err=%v", found, history, err)
	}
	if got := history.Migrations[0].Legacy; got != migration.ForBinding(legacy) {
		t.Fatalf("migration replaced the predecessor's saved daemon coordinates or logical facts: got=%+v want=%+v", got, migration.ForBinding(legacy))
	}
}

func TestMissingLogicalBindingRejectsMismatchedPendingPredecessorBeforePublication(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	oldClient, oldDaemon := supervisorfixture.InstallPair(t, filepath.Join(base, "predecessor"))
	clientPath, daemonPath := supervisorfixture.InstallPair(t, filepath.Join(base, "selected"))
	options := privateMigrationTestOptions(stateRoot, privateTestObservationTimeout)
	waitOwner, _ := ownPrivateRecoveryDaemonWaits(t, stateRoot)
	options.DaemonWaitOwner = waitOwner
	legacy := bindPrivateSetupForTest(t, stateRoot, oldClient, oldDaemon, options)
	ownPrivateMigrationTestClient(t, legacy)
	current := preparePrivateCandidateForTest(t, stateRoot, clientPath, daemonPath, legacy.options)
	pending := migration.Record{
		SchemaVersion: task.SchemaVersion,
		Legacy:        migration.ForBinding(legacy.Binding()),
		Successor:     migration.ForBinding(current.Binding()),
	}
	pending.Legacy.ConfigDigest = taskdigest.ComputeSHA256([]byte("another predecessor config"))
	privateBase := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := publishPrivateMigrationState(privateBase, pending); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(identityrecord.BindingPath(stateRoot)); err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Tree(t, stateRoot)
	err := WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		return current.MigratePrivateSupervisorWithLock(ctx, stateRoot)
	})
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("mismatched pending predecessor was accepted: %v", err)
	}
	if after := fixturefiles.Tree(t, stateRoot); !reflect.DeepEqual(before, after) {
		t.Fatal("mismatched pending predecessor published or changed durable generation state")
	}
	supervisorfixture.AssertStarts(t, stateRoot, 1)
}

func TestMissingLogicalBindingRejectsUnmarkedHistoricalDaemonWithoutFullReference(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	oldClient, oldDaemon := supervisorfixture.InstallPair(t, filepath.Join(base, "predecessor"))
	clientPath, daemonPath := supervisorfixture.InstallPair(t, filepath.Join(base, "selected"))
	options := privateMigrationTestOptions(stateRoot, privateTestObservationTimeout)
	waitOwner, _ := ownPrivateRecoveryDaemonWaits(t, stateRoot)
	options.DaemonWaitOwner = waitOwner
	legacy := bindPrivateSetupForTest(t, stateRoot, oldClient, oldDaemon, options)
	ownPrivateMigrationTestClient(t, legacy)
	current := preparePrivateCandidateForTest(t, stateRoot, clientPath, daemonPath, legacy.options)
	identity := migration.ForBinding(legacy.Binding())
	// A frozen historical digest is decoded record data. It proves no installed
	// bytes and supplies neither the absent old client nor resolver provenance.
	_, historical := testsupport.LegacyRef(t)
	identity.ExecutableIdentity = ""
	identity.SHA256 = historical.DaemonSHA256
	fixturefiles.WriteRecord(t, identityrecord.DaemonPath(filepath.Join(stateRoot, privatepath.SupervisorDirectory)), identity)
	if err := os.Remove(identityrecord.BindingPath(stateRoot)); err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Tree(t, stateRoot)
	err := WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		return current.MigratePrivateSupervisorWithLock(ctx, stateRoot)
	})
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("unmarked historical daemon supplied a complete predecessor binding: %v", err)
	}
	if after := fixturefiles.Tree(t, stateRoot); !reflect.DeepEqual(before, after) {
		t.Fatal("incomplete historical predecessor was relabeled or published")
	}
	supervisorfixture.AssertStarts(t, stateRoot, 1)
}

func TestMigratePrivateSupervisorRejectsChangedConfigWithoutLogicalPredecessorProof(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	clientPath := filepath.Join(base, "pueue")
	oldDaemonPath := filepath.Join(base, "old-pueued")
	currentDaemonPath := filepath.Join(base, "current-pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, oldDaemonPath, supervisorfixture.Daemon)
	supervisorfixture.WriteExecutable(t, currentDaemonPath, supervisorfixture.Daemon+"\n# current bundle\n")
	options := privateMigrationTestOptions(stateRoot, privateTestObservationTimeout)
	legacy, err := BindPrivate(context.Background(), clientPath, oldDaemonPath, stateRoot, options)
	if err != nil {
		t.Fatal(err)
	}
	legacyBinding := legacy.Binding()
	t.Cleanup(func() {
		supervisorfixture.RemoveDaemonState(t, stateRoot)
	})
	identityPath := identityrecord.DaemonPath(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	fixturefiles.WriteRecord(t, identityPath, migration.ForBinding(legacyBinding))
	configData, err := os.ReadFile(legacyBinding.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	configData = append(configData, []byte("# changed logical generation\n")...)
	if writeErr := os.WriteFile(legacyBinding.ConfigPath, configData, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if removeErr := os.Remove(identityrecord.BindingPath(stateRoot)); removeErr != nil {
		t.Fatal(removeErr)
	}
	current, err := Bind(context.Background(), clientPath, legacyBinding.ConfigPath, options)
	if err != nil {
		t.Fatal(err)
	}
	if err := attachPrivateDaemon(current, currentDaemonPath); err != nil {
		t.Fatal(err)
	}
	identityBefore := fixturefiles.Read(t, identityPath)
	configBefore := fixturefiles.Read(t, legacyBinding.ConfigPath)
	if err := WithBootstrapLock(context.Background(), stateRoot, func() error {
		return current.MigratePrivateSupervisorWithLock(context.Background(), stateRoot)
	}); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("changed config was accepted without durable predecessor provenance: %v", err)
	}
	supervisorfixture.AssertStarts(t, stateRoot, 1)
	if got := fixturefiles.Read(t, identityPath); !bytes.Equal(got, identityBefore) {
		t.Fatal("changed-config refusal rewrote daemon provenance")
	}
	if got := fixturefiles.Read(t, legacyBinding.ConfigPath); !bytes.Equal(got, configBefore) {
		t.Fatal("changed-config refusal rewrote the saved config")
	}
	if _, err := os.Stat(identityrecord.BindingPath(stateRoot)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("changed-config refusal published a logical binding: %v", err)
	}
}

func TestMigratePrivateSupervisorRejectsSemanticallyChangedCompleteIdentityWithoutRelabeling(t *testing.T) {
	fixture := newSemanticallyChangedPrivateMigrationFixture(t)
	t.Cleanup(func() {
		supervisorfixture.RemoveDaemonState(t, fixture.stateRoot)
	})

	bindingPath := identityrecord.BindingPath(fixture.stateRoot)
	historyPath := migrationhistory.Path(filepath.Join(fixture.stateRoot, privatepath.SupervisorDirectory))
	bindingBefore, bindingPresentBefore := fixturefiles.Snapshot(t, bindingPath)
	historyBefore, historyPresentBefore := fixturefiles.Snapshot(t, historyPath)
	identityBefore := fixturefiles.Read(t, fixture.identityPath)
	configBefore := fixturefiles.Read(t, fixture.configPath)
	err := WithBootstrapLock(context.Background(), fixture.stateRoot, func() error {
		return fixture.current.MigratePrivateSupervisorWithLock(context.Background(), fixture.stateRoot)
	})
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("live daemon response through changed generation was accepted as predecessor proof: %v", err)
	}
	fixturefiles.AssertUnchanged(t, bindingPath, bindingBefore, bindingPresentBefore)
	fixturefiles.AssertUnchanged(t, historyPath, historyBefore, historyPresentBefore)
	if got := fixturefiles.Read(t, fixture.identityPath); !bytes.Equal(got, identityBefore) {
		t.Fatal("semantic-generation refusal changed daemon provenance")
	}
	if got := fixturefiles.Read(t, fixture.configPath); !bytes.Equal(got, configBefore) {
		t.Fatal("semantic-generation refusal changed the current config")
	}
}

func newSemanticallyChangedPrivateMigrationFixture(t *testing.T) semanticallyChangedPrivateMigrationFixture {
	t.Helper()
	base, stateRoot := rootfixture.Roots(t)
	clientPath := filepath.Join(base, "pueue")
	daemonPath := filepath.Join(base, "pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, daemonPath, supervisorfixture.Daemon)
	options := privateMigrationTestOptions(stateRoot, privateTestObservationTimeout)
	legacy, bindErr := BindPrivate(context.Background(), clientPath, daemonPath, stateRoot, options)
	if bindErr != nil {
		t.Fatal(bindErr)
	}
	legacyBinding := legacy.Binding()
	identityPath := identityrecord.DaemonPath(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
	fixturefiles.WriteRecord(t, identityPath, migration.ForBinding(legacyBinding))
	configPath := legacyBinding.ConfigPath
	configData := fixturefiles.Read(t, configPath)
	const showConfirmation = "  show_confirmation_questions: false\n"
	semanticConfig := strings.Replace(string(configData), showConfirmation, showConfirmation+"  edit_mode: files\n", 1)
	if semanticConfig == string(configData) {
		t.Fatal("test fixture did not find the client configuration anchor")
	}
	if writeErr := os.WriteFile(configPath, []byte(semanticConfig), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if removeErr := os.Remove(identityrecord.BindingPath(stateRoot)); removeErr != nil {
		t.Fatal(removeErr)
	}
	current, currentErr := Bind(context.Background(), clientPath, configPath, options)
	if currentErr != nil {
		t.Fatal(currentErr)
	}
	if attachErr := attachPrivateDaemon(current, daemonPath); attachErr != nil {
		t.Fatal(attachErr)
	}
	if supervisorref.SameSupervisorIdentity(current.Binding(), legacyBinding) {
		t.Fatal("semantic config change did not create a distinct logical generation")
	}
	if current.Binding().Endpoint != legacyBinding.Endpoint {
		t.Fatalf("semantic config fixture changed endpoint: current=%+v legacy=%+v", current.Binding(), legacyBinding)
	}
	ready, readyErr := current.availableForBootstrap(context.Background())
	if readyErr != nil || !ready {
		t.Fatalf("live predecessor was not reachable through the changed generation: ready=%t err=%v", ready, readyErr)
	}
	return semanticallyChangedPrivateMigrationFixture{stateRoot: stateRoot, configPath: configPath, identityPath: identityPath, legacy: legacy, current: current}
}

func TestRetirePrivateRecoveryBindingRemovesStaleAliasAfterSuccessorReady(t *testing.T) {
	fixture := supervisorfixture.New(t)
	legacy := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	if err := legacy.PersistPrivateRecoveryBinding(fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	currentDaemon := filepath.Join(filepath.Dir(fixture.DaemonPath), "current-pueued")
	supervisorfixture.WriteExecutable(t, currentDaemon, supervisorfixture.Daemon+"\n# successor\n")
	successor := legacy.Binding()
	successor.ConfigDigest = taskdigest.ComputeSHA256([]byte("successor-config"))
	successor.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("successor-resolved-config"))
	successor.Endpoint = "unix:/successor.sock"
	successor.DaemonExecutable = supervisorfixture.CanonicalExecutable(t, currentDaemon)
	successor.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	successor.ClientSHA256, successor.DaemonSHA256 = "", ""
	seedPrivateRecoveryRetirementSuccessor(t, fixture.StateRoot, legacy.Binding(), successor)
	if err := WithBootstrapLock(context.Background(), fixture.StateRoot, func() error {
		return RetirePrivateRecoveryBindingWithOptionsContext(t.Context(), fixture.StateRoot, successor, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}})
	}); err != nil {
		t.Fatalf("stale recovery alias was not retired: %v", err)
	}
	if _, err := os.Stat(recoverybinding.RecordPath(fixture.StateRoot)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale recovery record remained after retirement: %v", err)
	}
}

func TestRetirePrivateRecoveryBindingContextRejectsCanceledContextWithoutMutation(t *testing.T) {
	fixture := supervisorfixture.New(t)
	legacy := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	if err := legacy.PersistPrivateRecoveryBinding(fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	paths := []string{recoverybinding.RecordPath(fixture.StateRoot), recoverybinding.ConfigPath(fixture.StateRoot)}
	before := fixturefiles.SnapshotAll(t, paths)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RetirePrivateRecoveryBindingWithOptionsContext(ctx, fixture.StateRoot, legacy.Binding(), Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled alias retirement error = %v, want context cancellation", err)
	}
	after := fixturefiles.SnapshotAll(t, paths)
	for path, want := range before {
		if got, found := after[path]; !found || !bytes.Equal(got, want) {
			t.Fatalf("canceled alias retirement changed %s", path)
		}
	}
}

func TestRetirePrivateRecoveryBindingRemovesAliasForSameSuccessor(t *testing.T) {
	fixture := supervisorfixture.New(t)
	legacy := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	if err := legacy.PersistPrivateRecoveryBinding(fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	currentDaemon := filepath.Join(filepath.Dir(fixture.DaemonPath), "same-logical-successor-pueued")
	supervisorfixture.WriteExecutable(t, currentDaemon, supervisorfixture.Daemon+"\n# same logical successor\n")
	successor := legacy.Binding()
	successor.DaemonExecutable = supervisorfixture.CanonicalExecutable(t, currentDaemon)
	successor.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	successor.ClientSHA256, successor.DaemonSHA256 = "", ""
	seedPrivateRecoveryRetirementSuccessor(t, fixture.StateRoot, legacy.Binding(), successor)
	if err := WithBootstrapLock(context.Background(), fixture.StateRoot, func() error {
		return RetirePrivateRecoveryBindingWithOptionsContext(t.Context(), fixture.StateRoot, successor, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}})
	}); err != nil {
		t.Fatalf("same-identity recovery alias was not retired: %v", err)
	}
	if _, err := os.Stat(recoverybinding.RecordPath(fixture.StateRoot)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("same-identity recovery record remained after retirement: %v", err)
	}
}

func TestRetirePrivateRecoveryBindingRejectsUnrelatedSuccessor(t *testing.T) {
	fixture := supervisorfixture.New(t)
	legacy := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	if err := legacy.PersistPrivateRecoveryBinding(fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	currentDaemon := filepath.Join(filepath.Dir(fixture.DaemonPath), "current-pueued")
	otherDaemon := filepath.Join(filepath.Dir(fixture.DaemonPath), "other-pueued")
	supervisorfixture.WriteExecutable(t, currentDaemon, supervisorfixture.Daemon+"\n# current successor\n")
	supervisorfixture.WriteExecutable(t, otherDaemon, supervisorfixture.Daemon+"\n# unrelated successor\n")
	successor := legacy.Binding()
	successor.DaemonExecutable = supervisorfixture.CanonicalExecutable(t, currentDaemon)
	successor.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	successor.ClientSHA256, successor.DaemonSHA256 = "", ""
	seedPrivateRecoveryRetirementSuccessor(t, fixture.StateRoot, legacy.Binding(), successor)
	recordBefore := fixturefiles.Read(t, recoverybinding.RecordPath(fixture.StateRoot))
	configBefore := fixturefiles.Read(t, recoverybinding.ConfigPath(fixture.StateRoot))
	unrelated := successor
	unrelated.DaemonExecutable = supervisorfixture.CanonicalExecutable(t, otherDaemon)
	unrelated.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	unrelated.ClientSHA256, unrelated.DaemonSHA256 = "", ""
	if err := WithBootstrapLock(context.Background(), fixture.StateRoot, func() error {
		return RetirePrivateRecoveryBindingWithOptionsContext(t.Context(), fixture.StateRoot, unrelated, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}})
	}); err == nil {
		t.Fatal("unrelated successor was allowed to retire the active recovery alias")
	}
	if _, err := os.Stat(recoverybinding.RecordPath(fixture.StateRoot)); err != nil {
		t.Fatalf("recovery record was removed after unrelated retirement attempt: %v", err)
	}
	if _, err := os.Stat(recoverybinding.ConfigPath(fixture.StateRoot)); err != nil {
		t.Fatalf("recovery config was removed after unrelated retirement attempt: %v", err)
	}
	if got := fixturefiles.Read(t, recoverybinding.RecordPath(fixture.StateRoot)); !bytes.Equal(got, recordBefore) {
		t.Fatal("unrelated retirement changed the recovery record")
	}
	if got := fixturefiles.Read(t, recoverybinding.ConfigPath(fixture.StateRoot)); !bytes.Equal(got, configBefore) {
		t.Fatal("unrelated retirement changed the recovery config")
	}
}

func TestRetirePrivateRecoveryBindingRejectsMismatchedSuccessorHistory(t *testing.T) {
	fixture := supervisorfixture.New(t)
	legacy := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	if err := legacy.PersistPrivateRecoveryBinding(fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	currentDaemon := filepath.Join(filepath.Dir(fixture.DaemonPath), "history-current-pueued")
	otherDaemon := filepath.Join(filepath.Dir(fixture.DaemonPath), "history-other-pueued")
	supervisorfixture.WriteExecutable(t, currentDaemon, supervisorfixture.Daemon+"\n# current successor\n")
	supervisorfixture.WriteExecutable(t, otherDaemon, supervisorfixture.Daemon+"\n# history mismatch\n")
	successor := legacy.Binding()
	successor.DaemonExecutable = supervisorfixture.CanonicalExecutable(t, currentDaemon)
	successor.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	successor.ClientSHA256, successor.DaemonSHA256 = "", ""
	seedPrivateRecoveryRetirementSuccessor(t, fixture.StateRoot, legacy.Binding(), successor)
	historyPath := migrationhistory.Path(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory))
	history, found, err := migrationhistory.Read(filepath.Dir(historyPath))
	if err != nil || !found {
		t.Fatalf("successor history was not seeded: found=%t err=%v", found, err)
	}
	history.Migrations[0].Successor.Executable = supervisorfixture.CanonicalExecutable(t, otherDaemon)
	history.Migrations[0].Successor.Executable = supervisorfixture.CanonicalExecutable(t, otherDaemon)
	fixturefiles.WriteRecord(t, historyPath, history)
	recordBefore := fixturefiles.Read(t, recoverybinding.RecordPath(fixture.StateRoot))
	configBefore := fixturefiles.Read(t, recoverybinding.ConfigPath(fixture.StateRoot))
	if err := RetirePrivateRecoveryBindingWithOptionsContext(t.Context(), fixture.StateRoot, successor, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}}); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("mismatched successor history was accepted: %v", err)
	}
	if got := fixturefiles.Read(t, recoverybinding.RecordPath(fixture.StateRoot)); !bytes.Equal(got, recordBefore) {
		t.Fatal("mismatched successor history changed the recovery record")
	}
	if got := fixturefiles.Read(t, recoverybinding.ConfigPath(fixture.StateRoot)); !bytes.Equal(got, configBefore) {
		t.Fatal("mismatched successor history changed the recovery config")
	}
}

func TestRetirePrivateRecoveryBindingRejectsIncompletePredecessorShutdown(t *testing.T) {
	fixture := supervisorfixture.New(t)
	legacy := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	if err := legacy.PersistPrivateRecoveryBinding(fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	successorDaemon := filepath.Join(filepath.Dir(fixture.DaemonPath), "incomplete-successor-pueued")
	supervisorfixture.WriteExecutable(t, successorDaemon, supervisorfixture.Daemon+"\n# incomplete-history successor\n")
	successor := legacy.Binding()
	successor.DaemonExecutable = supervisorfixture.CanonicalExecutable(t, successorDaemon)
	successor.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	successor.ClientSHA256, successor.DaemonSHA256 = "", ""
	seedPrivateRecoveryRetirementSuccessor(t, fixture.StateRoot, legacy.Binding(), successor)
	historyPath := migrationhistory.Path(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory))
	fixturefiles.WriteRecord(t, historyPath, migration.History{
		SchemaVersion: task.SchemaVersion,
		Migrations: []migration.Record{{
			SchemaVersion: task.SchemaVersion,
			Legacy:        migration.ForBinding(legacy.Binding()),
			Successor:     migration.ForBinding(successor),
			LegacyPID:     101,
			LegacyStopped: false,
		}},
	})

	paths := []string{
		recoverybinding.ConfigPath(fixture.StateRoot),
		recoverybinding.RecordPath(fixture.StateRoot),
		recoverybinding.PendingConfigPath(fixture.StateRoot),
		recoverybinding.PendingRecordPath(fixture.StateRoot),
	}
	before := fixturefiles.SnapshotAll(t, paths)
	if err := RetirePrivateRecoveryBindingWithOptionsContext(t.Context(), fixture.StateRoot, successor, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}}); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("incomplete predecessor shutdown history was accepted: %v", err)
	}
	after := fixturefiles.SnapshotAll(t, paths)
	if len(after) != len(before) {
		t.Fatalf("incomplete-history refusal changed recovery alias artifact set: before=%d after=%d", len(before), len(after))
	}
	for path, want := range before {
		got, ok := after[path]
		if !ok || !bytes.Equal(got, want) {
			t.Fatalf("incomplete-history refusal changed recovery alias artifact %s", path)
		}
	}
}

func seedPrivateRecoveryRetirementSuccessor(t *testing.T, stateRoot string, legacy, successor supervisorref.SupervisorRef) {
	t.Helper()
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := publishPrivateDaemonIdentity(base, successor); err != nil {
		t.Fatal(err)
	}
	if err := appendPrivateMigrationHistory(base, migration.Record{
		SchemaVersion: task.SchemaVersion,
		Legacy:        migration.ForBinding(legacy),
		Successor:     migration.ForBinding(successor),
		LegacyPID:     101,
		LegacyStopped: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRetirePrivateRecoveryBindingRetriesOrphanedConfig(t *testing.T) {
	fixture := supervisorfixture.New(t)
	legacy := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	if err := legacy.PersistPrivateRecoveryBinding(fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	successorDaemon := filepath.Join(filepath.Dir(fixture.DaemonPath), "orphan-successor-pueued")
	supervisorfixture.WriteExecutable(t, successorDaemon, supervisorfixture.Daemon+"\n# orphan cleanup successor\n")
	successor := legacy.Binding()
	successor.DaemonExecutable = supervisorfixture.CanonicalExecutable(t, successorDaemon)
	successor.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	successor.ClientSHA256, successor.DaemonSHA256 = "", ""
	seedPrivateRecoveryRetirementSuccessor(t, fixture.StateRoot, legacy.Binding(), successor)
	if err := os.Remove(recoverybinding.RecordPath(fixture.StateRoot)); err != nil {
		t.Fatal(err)
	}
	if err := RetirePrivateRecoveryBindingWithOptionsContext(t.Context(), fixture.StateRoot, successor, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}}); err != nil {
		t.Fatalf("orphaned recovery config was not retired: %v", err)
	}
	if _, err := os.Stat(recoverybinding.ConfigPath(fixture.StateRoot)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphaned recovery config remained after retirement: %v", err)
	}
}

func TestRetirePrivateRecoveryBindingRejectsAmbiguousOrphanedConfig(t *testing.T) {
	fixture := supervisorfixture.New(t)
	legacy := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	if err := legacy.PersistPrivateRecoveryBinding(fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(recoverybinding.RecordPath(fixture.StateRoot)); err != nil {
		t.Fatal(err)
	}
	configBefore := fixturefiles.Read(t, recoverybinding.ConfigPath(fixture.StateRoot))
	if err := RetirePrivateRecoveryBindingWithOptionsContext(t.Context(), fixture.StateRoot, legacy.Binding(), Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}}); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("ambiguous orphaned recovery config was retired: %v", err)
	}
	if got := fixturefiles.Read(t, recoverybinding.ConfigPath(fixture.StateRoot)); !bytes.Equal(got, configBefore) {
		t.Fatal("ambiguous orphaned recovery config changed")
	}
}

func TestRetirePrivateRecoveryBindingCleansPartiallyRemovedRecord(t *testing.T) {
	fixture := supervisorfixture.New(t)
	legacy := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	if err := legacy.PersistPrivateRecoveryBinding(fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	successorDaemon := filepath.Join(filepath.Dir(fixture.DaemonPath), "partial-successor-pueued")
	supervisorfixture.WriteExecutable(t, successorDaemon, supervisorfixture.Daemon+"\n# partial cleanup successor\n")
	successor := legacy.Binding()
	successor.DaemonExecutable = supervisorfixture.CanonicalExecutable(t, successorDaemon)
	successor.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	successor.ClientSHA256, successor.DaemonSHA256 = "", ""
	seedPrivateRecoveryRetirementSuccessor(t, fixture.StateRoot, legacy.Binding(), successor)
	if err := os.Remove(recoverybinding.ConfigPath(fixture.StateRoot)); err != nil {
		t.Fatal(err)
	}
	if err := RetirePrivateRecoveryBindingWithOptionsContext(t.Context(), fixture.StateRoot, successor, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}}); err != nil {
		t.Fatalf("partially removed recovery record was not retired: %v", err)
	}
	for _, path := range []string{recoverybinding.RecordPath(fixture.StateRoot), recoverybinding.ConfigPath(fixture.StateRoot)} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("partial recovery artifact remained at %s: %v", path, err)
		}
	}
}

func TestMissingLogicalBindingResumesStoppedSuccessor(t *testing.T) {
	base, root := rootfixture.Roots(t)
	oldClient, oldDaemon := supervisorfixture.InstallPair(t, filepath.Join(base, "predecessor"))
	clientPath, daemonPath := supervisorfixture.InstallPair(t, filepath.Join(base, "successor"))
	options := privateMigrationTestOptions(root, privateTestObservationTimeout)
	waitOwner, _ := ownPrivateRecoveryDaemonWaits(t, root)
	options.DaemonWaitOwner = waitOwner
	legacy := bindPrivateSetupForTest(t, root, oldClient, oldDaemon, options)
	ownPrivateMigrationTestClient(t, legacy)
	current := preparePrivateCandidateForTest(t, root, clientPath, daemonPath, legacy.options)
	if err := WithBootstrapLockContext(t.Context(), root, func(ctx context.Context) error {
		return current.MigratePrivateSupervisorWithLock(ctx, root)
	}); err != nil {
		t.Fatal(err)
	}
	privateBase := filepath.Join(root, privatepath.SupervisorDirectory)
	history, found, err := migrationhistory.Read(privateBase)
	if err != nil || !found || len(history.Migrations) != 1 {
		t.Fatalf("completed migration history: %+v found=%t err=%v", history, found, err)
	}
	if err := WithBootstrapLockContext(t.Context(), root, func(ctx context.Context) error {
		if err := publishPrivateMigrationStateContext(ctx, privateBase, history.Migrations[0], legacy.options.PrivateGenerationGuard); err != nil {
			return err
		}
		if err := os.Remove(identityrecord.BindingPath(root)); err != nil {
			return err
		}
		return current.MigratePrivateSupervisorWithLock(ctx, root)
	}); err != nil {
		t.Fatalf("stopped successor could not recover its missing logical binding: %v", err)
	}
	supervisorfixture.AssertBinding(t, root, current.Binding())
	supervisorfixture.AssertStarts(t, root, 2)
	if pending, err := generationhistory.Pending(root); err != nil || pending {
		t.Fatalf("stopped replay retained migration journal: pending=%t err=%v", pending, err)
	}
}

// A fresh migration over an existing binding acts on the predecessor records
// it read: it proves them before it publishes migration intent or stops the
// predecessor. A failed proof is uncertain and takes no effect; the retry
// migrates.
func TestFreshMigrationProvesItsPredecessorBeforeIntent(t *testing.T) {
	store := rootfixture.Store(t, testsupport.CanonicalTemp(t))
	stateRoot := store.Root
	base := filepath.Dir(stateRoot)
	legacyClient, legacyDaemon := supervisorfixture.InstallPair(t, filepath.Join(base, "predecessor"))
	successorClient, successorDaemon := supervisorfixture.InstallPair(t, filepath.Join(base, "successor"))
	options := privateMigrationTestOptions(stateRoot, privateTestObservationTimeout)
	waitOwner, _ := ownPrivateRecoveryDaemonWaits(t, stateRoot)
	options.DaemonWaitOwner = waitOwner
	legacy := bindPrivateSetupForTest(t, stateRoot, legacyClient, legacyDaemon, options)
	ownPrivateMigrationTestClient(t, legacy)
	successor := preparePrivateCandidateForTest(t, stateRoot, successorClient, successorDaemon, legacy.options)
	privateBase := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	migrate := func(blocked bool) error {
		return WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
			if blocked {
				unblock := publicationfixture.BlockDirectoryBarrier(t, privateBase)
				defer unblock()
			}
			return successor.MigratePrivateSupervisorWithLock(ctx, stateRoot)
		})
	}
	err := migrate(true)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("migration over unproven predecessor records = %v, want uncertain durability alone", err)
	}
	if _, found, readErr := migrationjournal.Read(privateBase); readErr != nil || found {
		t.Fatalf("migration over unproven predecessor records published intent: found=%t err=%v", found, readErr)
	}
	supervisorfixture.AssertStarts(t, stateRoot, 1)
	if err = migrate(false); err != nil {
		t.Fatalf("migration after the proof recovered: %v", err)
	}
	supervisorfixture.AssertBinding(t, stateRoot, successor.Binding())
}

// bindingAbsentFixture binds a live private supervisor whose logical binding
// record is missing while its daemon identity record remains.
func bindingAbsentFixture(t *testing.T) (supervisorfixture.Paths, *Client) {
	t.Helper()
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	binding := client.Binding()
	fixturefiles.WriteRecord(t, identityrecord.DaemonPath(filepath.Dir(binding.ConfigPath)), migration.ForBinding(binding))
	if err := os.Remove(identityrecord.BindingPath(fixture.StateRoot)); err != nil {
		t.Fatal(err)
	}
	return fixture, client
}

// assertBindingPublishedOnlyAfterProof runs publish with the private barrier
// failing, then cleared: the first is uncertain and publishes nothing, the
// retry publishes the exact binding.
func assertBindingPublishedOnlyAfterProof(t *testing.T, stateRoot string, want supervisorref.SupervisorRef, publish func(context.Context) error) {
	t.Helper()
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	err := WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		unblock := publicationfixture.BlockDirectoryBarrier(t, base)
		defer unblock()
		return publish(ctx)
	})
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("binding publication over an unproven daemon identity = %v, want uncertain durability alone", err)
	}
	if _, found, readErr := bindingrecord.Read(stateRoot); readErr != nil || found {
		t.Fatalf("binding published over an unproven daemon identity: found=%t err=%v", found, readErr)
	}
	err = WithBootstrapLockContext(t.Context(), stateRoot, publish)
	if published, found, readErr := bindingrecord.Read(stateRoot); err != nil || readErr != nil || !found || published != want {
		t.Fatalf("binding publication after the proof recovered = %v; published=%+v found=%t read=%v", err, published, found, readErr)
	}
}

func TestAdoptedBindingIsPublishedOnlyOnAProvenIdentity(t *testing.T) {
	fixture, client := bindingAbsentFixture(t)
	assertBindingPublishedOnlyAfterProof(t, fixture.StateRoot, client.Binding(), func(ctx context.Context) error {
		if err := client.StartPrivate(ctx, fixture.StateRoot); err != nil {
			return err
		}
		return client.EnsurePrivateSupervisorBindingWithLock(ctx, fixture.StateRoot)
	})
}

func TestRestoredBindingIsPublishedOnlyOnAProvenIdentity(t *testing.T) {
	fixture, client := bindingAbsentFixture(t)
	binding := client.Binding()
	assertBindingPublishedOnlyAfterProof(t, fixture.StateRoot, binding, func(ctx context.Context) error {
		return restoreExpectedPrivateSupervisorBinding(ctx, fixture.StateRoot, &binding, client.options.PrivateGenerationGuard)
	})
}

// Legacy recovery restarts the exact saved generation from the daemon
// identity it read, so that record is proven before the restart. A failed
// proof is uncertain, restarts nothing and publishes no binding; the retry
// restores the generation.
func TestLegacyRecoveryProvesItsIdentityBeforeRestart(t *testing.T) {
	fixture := newCompletedPrivateLegacyTestFixture(t)
	if err := os.Remove(identityrecord.BindingPath(fixture.stateRoot)); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.RemovePID(t, fixture.stateRoot)
	unblock := publicationfixture.BlockDirectoryBarrier(t, filepath.Join(fixture.stateRoot, privatepath.SupervisorDirectory))
	recovery, err := AttemptPrivateRecovery(t.Context(), fixture.stateRoot, fixture.saved, fixture.clientPath, fixture.daemonPath, fixture.options)
	unblock()
	if !errors.Is(err, prooferr.ErrUncertainDurability) || recovery.Client() != nil {
		t.Fatalf("legacy recovery over an unproven identity = %+v, %v; want uncertain durability and no client", recovery, err)
	}
	supervisorfixture.AssertStarts(t, fixture.stateRoot, 1)
	if _, found, readErr := bindingrecord.Read(fixture.stateRoot); readErr != nil || found {
		t.Fatalf("legacy recovery over an unproven identity published a binding: found=%t err=%v", found, readErr)
	}
	recovery, err = AttemptPrivateRecovery(t.Context(), fixture.stateRoot, fixture.saved, fixture.clientPath, fixture.daemonPath, fixture.options)
	assertPrivateRecoverySucceeded(t, recovery, err)
	supervisorfixture.AssertStarts(t, fixture.stateRoot, 2)
	recovered := recovery.Client()
	if err = recovered.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = recovered.WaitUnavailable(t.Context()); err != nil {
		t.Fatal(err)
	}
}
