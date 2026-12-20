package pueue

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/managedconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/provision"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/socketfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	"github.com/hishamkaram/delegation-layer/internal/pueue/socketpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestBindSavedRejectsChangedLogicalSupervisor(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	saved := fake.client.Binding()
	data, err := os.ReadFile(fake.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(fake.configPath, append(data, '\n'), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if _, err := BindSaved(context.Background(), saved, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, Environment: fake.environment}); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("saved binding accepted changed logical supervisor: %v", err)
	}
}

func TestBindSavedForMigrationAcceptsChangedConfigAtSameEndpoint(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	saved := fake.client.Binding()
	data, err := os.ReadFile(fake.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(fake.configPath, append(data, '\n'), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	migration, err := BindSavedForMigrationWithClient(context.Background(), saved, "", Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, Environment: fake.environment})
	if err != nil {
		t.Fatalf("migration binding rejected compatible config drift: %v", err)
	}
	defer func() {
		if err := migration.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	if migration.Binding() != saved {
		t.Fatalf("migration changed durable legacy identity: got=%+v want=%+v", migration.Binding(), saved)
	}
	if err := migration.Ready(context.Background()); err != nil {
		t.Fatalf("migration binding could not inspect the saved endpoint: %v", err)
	}
}

func TestBindSavedForMigrationRejectsPrivateStatePathDriftAtSameEndpoint(t *testing.T) {
	fixture := supervisorfixture.New(t)
	first := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	saved := first.Binding()
	configPath := saved.ConfigPath
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	oldData := strconv.Quote(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "data"))
	newData := strconv.Quote(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "other-data"))
	changed := strings.Replace(string(data), "pueue_directory: "+oldData, "pueue_directory: "+newData, 1)
	if changed == string(data) {
		t.Fatal("private fixture data path was not changed")
	}
	if writeErr := os.WriteFile(configPath, []byte(changed), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if _, err := BindSavedForMigrationWithClient(context.Background(), saved, "", Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}}); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("private state path drift was accepted: %v", err)
	}
}

func TestBindSavedForMigrationUsesSavedEndpointAfterPrivateConfigDrift(t *testing.T) {
	fixture := supervisorfixture.New(t)
	first := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	saved := first.Binding()
	configPath := saved.ConfigPath
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	oldSocket := strconv.Quote(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "pueue.sock"))
	newSocket := strconv.Quote(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "current.sock"))
	changed := strings.Replace(string(data), "unix_socket_path: "+oldSocket, "unix_socket_path: "+newSocket, 1)
	if changed == string(data) {
		t.Fatal("private fixture socket path was not changed")
	}
	if writeErr := os.WriteFile(configPath, []byte(changed), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	migration, err := BindSavedForMigrationWithClient(context.Background(), saved, "", Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}})
	if err != nil {
		t.Fatalf("migration binding rejected endpoint drift: %v", err)
	}
	defer func() {
		if err := migration.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	if migration.Binding() != saved || migration.runtimeBinding.Endpoint != saved.Endpoint {
		t.Fatalf("migration did not retain the saved endpoint: durable=%+v runtime=%+v saved=%+v", migration.Binding(), migration.runtimeBinding, saved)
	}
	if migration.runtimeBinding.ConfigPath == saved.ConfigPath {
		t.Fatal("endpoint migration reused the changed config instead of an isolated recovery config")
	}
	if err := migration.Ready(context.Background()); err != nil {
		t.Fatalf("migration binding could not inspect the saved endpoint: %v", err)
	}
}

func TestCompactPrivateEndpointMigrationAndRecoveryUseSavedEndpoint(t *testing.T) {
	fixture := supervisorfixture.New(t)
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	if err := provision.Base(base); err != nil {
		t.Fatal(err)
	}
	if err := markPrivateBootstrapPending(fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	configPath := supervisorroot.ConfigPath(fixture.StateRoot)
	if err := configrecord.Create(configPath, base, managedconfig.YAML(base, filepath.Join(base, "s"), supervisorfixture.InstalledCallback(t, fixture.StateRoot))); err != nil {
		t.Fatal(err)
	}
	first := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	saved := first.Binding()
	if saved.Endpoint != "unix:"+filepath.Join(base, "s") {
		t.Fatalf("saved compact endpoint = %q", saved.Endpoint)
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := protocolconfig.ConfigWithSocketPath(data, filepath.Join(base, "t"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(configPath, changed, 0o600); err != nil {
		t.Fatal(err)
	}

	migration, err := BindSavedForMigrationWithClient(context.Background(), saved, "", Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}})
	if err != nil {
		t.Fatalf("compact endpoint migration failed: %v", err)
	}
	if migration.runtimeBinding.Endpoint != saved.Endpoint {
		t.Fatalf("migration endpoint = %q, want %q", migration.runtimeBinding.Endpoint, saved.Endpoint)
	}
	if err = migration.PersistPrivateRecoveryBinding(fixture.StateRoot); err != nil {
		t.Fatalf("persist compact recovery binding: %v", err)
	}
	if err = migration.Close(); err != nil {
		t.Fatal(err)
	}

	recovery, err := AttemptPrivateRecovery(
		context.Background(),
		fixture.StateRoot,
		saved,
		fixture.ClientPath,
		fixture.DaemonPath,
		Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout},
	)
	recovered := recovery.Client()
	assertPrivateRecoverySucceeded(t, recovery, err)
	defer func() {
		if closeErr := recovered.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}()
	if recovered.runtimeBinding.Endpoint != saved.Endpoint {
		t.Fatalf("recovered endpoint = %q, want %q", recovered.runtimeBinding.Endpoint, saved.Endpoint)
	}
}

func TestRecoverSavedWithPairUsesCurrentExecutablesAfterSavedInstallRemoval(t *testing.T) {
	base, stateRoot := rootfixture.Roots(t)
	oldClient, oldDaemon := supervisorfixture.InstallPair(t, filepath.Join(base, "old"))
	currentClient, currentDaemon := supervisorfixture.InstallPair(t, filepath.Join(base, "current"))
	first := bindPrivateForTest(t, stateRoot, oldClient, oldDaemon)
	saved := first.Binding()
	configPath := saved.ConfigPath
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	oldSocket := strconv.Quote(filepath.Join(stateRoot, privatepath.SupervisorDirectory, "run", "pueue.sock"))
	newSocket := strconv.Quote(filepath.Join(stateRoot, privatepath.SupervisorDirectory, "run", "legacy.sock"))
	changed := strings.Replace(string(data), "unix_socket_path: "+oldSocket, "unix_socket_path: "+newSocket, 1)
	if changed == string(data) {
		t.Fatal("private fixture socket path was not changed")
	}
	if err = os.WriteFile(configPath, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	fixturefiles.Remove(t, filepath.Join(base, "old"))

	recovered, started, err := RecoverSavedWithPair(context.Background(), stateRoot, saved, currentClient, currentDaemon, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
	if err != nil {
		t.Fatalf("recovery with current pair failed against the reachable legacy endpoint: %v", err)
	}
	if started {
		t.Fatal("recovery started a daemon while the legacy endpoint was reachable")
	}
	if recovered.runtimeBinding.ClientExecutable != currentClient {
		t.Fatalf("recovery did not use the current client executable: %q", recovered.runtimeBinding.ClientExecutable)
	}
	if recovered.runtimeBinding.Endpoint != saved.Endpoint {
		t.Fatalf("recovery did not retain the legacy endpoint after config drift: got=%q want=%q", recovered.runtimeBinding.Endpoint, saved.Endpoint)
	}
	if shutdownErr := recovered.Shutdown(context.Background()); shutdownErr != nil {
		t.Fatal(shutdownErr)
	}
	if waitErr := recovered.WaitUnavailable(context.Background()); waitErr != nil {
		t.Fatal(waitErr)
	}

	restarted, started, err := RecoverSavedWithPair(context.Background(), stateRoot, saved, currentClient, currentDaemon, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
	if err != nil {
		t.Fatalf("recovery with current pair failed after the legacy install was removed: %v", err)
	}
	if !started {
		t.Fatal("recovery did not start the verified current daemon after the legacy endpoint became unavailable")
	}
	if restarted.runtimeBinding.DaemonExecutable != currentDaemon {
		t.Fatalf("recovery did not use the current daemon executable: %q", restarted.runtimeBinding.DaemonExecutable)
	}
	if shutdownErr := restarted.Shutdown(context.Background()); shutdownErr != nil {
		t.Fatal(shutdownErr)
	}
	if waitErr := restarted.WaitUnavailable(context.Background()); waitErr != nil {
		t.Fatal(waitErr)
	}
}

func TestRecoverPrivateUsesPersistedLegacyBindingAfterConfigDrift(t *testing.T) {
	fixture := supervisorfixture.New(t)
	first := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	saved := first.Binding()
	data, err := os.ReadFile(saved.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	oldSocket := strconv.Quote(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "pueue.sock"))
	newSocket := strconv.Quote(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "current.sock"))
	changed := strings.Replace(string(data), "unix_socket_path: "+oldSocket, "unix_socket_path: "+newSocket, 1)
	if changed == string(data) {
		t.Fatal("private fixture socket path was not changed")
	}
	if err = os.WriteFile(saved.ConfigPath, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}

	legacy, started, err := RecoverSavedWithPair(context.Background(), fixture.StateRoot, saved, fixture.ClientPath, fixture.DaemonPath, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
	if err != nil {
		t.Fatalf("legacy recovery failed: %v", err)
	}
	if started {
		t.Fatal("legacy recovery started a daemon while the endpoint was reachable")
	}
	if err = legacy.PersistPrivateRecoveryBinding(fixture.StateRoot); err != nil {
		t.Fatalf("persist legacy recovery binding: %v", err)
	}
	if _, err = os.Stat(recoverybinding.RecordPath(fixture.StateRoot)); err != nil {
		t.Fatalf("legacy recovery record was not published: %v", err)
	}

	recovery, err := AttemptPrivateRecovery(context.Background(), fixture.StateRoot, saved, fixture.ClientPath, fixture.DaemonPath, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
	recovered := recovery.Client()
	assertPrivateRecoverySucceeded(t, recovery, err)
	if recovered.runtimeBinding.ConfigPath != recoverybinding.ConfigPath(fixture.StateRoot) {
		t.Fatalf("recovery config path = %q, want durable legacy path", recovered.runtimeBinding.ConfigPath)
	}
	if recovered.runtimeBinding.Endpoint != saved.Endpoint {
		t.Fatalf("recovery endpoint = %q, want %q", recovered.runtimeBinding.Endpoint, saved.Endpoint)
	}
	if err = recovered.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = recovered.WaitUnavailable(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = legacy.Close(); err != nil {
		t.Fatal(err)
	}
	if err = recovered.ClearPrivateRecoveryBindingWithLock(t.Context(), fixture.StateRoot, saved); err != nil {
		t.Fatalf("clear persisted legacy recovery binding: %v", err)
	}
	if _, err = os.Stat(recoverybinding.RecordPath(fixture.StateRoot)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy recovery record remained after clear: %v", err)
	}
}

func TestPrivateIdentityPublicationRecoversTornPair(t *testing.T) {
	fixture := supervisorfixture.New(t)
	current := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	successorDaemon := filepath.Join(filepath.Dir(fixture.DaemonPath), "successor-pueued")
	supervisorfixture.WriteExecutable(t, successorDaemon, supervisorfixture.Daemon+"\n# successor\n")
	successor := current.Binding()
	successor.DaemonExecutable = supervisorfixture.CanonicalExecutable(t, successorDaemon)
	successor.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	successor.ClientSHA256, successor.DaemonSHA256 = "", ""
	pendingData, err := controlrecord.MarshalCanonical(identityrecord.Publication{
		SchemaVersion: task.SchemaVersion,
		Binding:       successor,
	})
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Dir(current.Binding().ConfigPath)
	if err = recordfile.Publish(base, identityrecord.PublicationPath(fixture.StateRoot), pendingData); err != nil {
		t.Fatal(err)
	}

	if err = WithBootstrapLock(context.Background(), fixture.StateRoot, func() error {
		_, recoverErr := recoverPrivateIdentityPublication(fixture.StateRoot)
		return recoverErr
	}); err != nil {
		t.Fatalf("torn private identity publication was not recovered: %v", err)
	}
	identity := supervisorfixture.ReadIdentity(t, fixture.StateRoot)
	if identity.Executable != successor.DaemonExecutable || identity.SHA256 != successor.DaemonSHA256 {
		t.Fatalf("daemon identity was not replayed from the publication journal: %+v", identity)
	}
	persisted, found, err := bindingrecord.Read(fixture.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if !found || !supervisorref.SameSupervisorIdentity(persisted, successor) {
		t.Fatalf("logical identity was not replayed from the publication journal: found=%t binding=%+v want=%+v", found, persisted, successor)
	}
	if _, err = os.Stat(identityrecord.PublicationPath(fixture.StateRoot)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("private identity publication journal remained: %v", err)
	}
}

func TestPrivateRecoveryPublicationRecoversAfterConfigOnlyStage(t *testing.T) {
	fixture := supervisorfixture.New(t)
	legacy := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	data, err := os.ReadFile(legacy.runtimeBinding.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	record := recoverybinding.Record{
		SchemaVersion: task.SchemaVersion,
		Supervisor:    legacy.Binding(),
		ConfigPath:    recoverybinding.ConfigPath(fixture.StateRoot),
		ConfigSHA256:  taskdigest.ComputeSHA256(data),
	}
	pendingData, err := controlrecord.MarshalCanonical(recoverybinding.Publication{
		SchemaVersion: task.SchemaVersion,
		Binding:       record,
	})
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	if err = recordfile.Publish(base, recoverybinding.PendingConfigPath(fixture.StateRoot), data); err != nil {
		t.Fatal(err)
	}
	if err = recordfile.Publish(base, recoverybinding.PendingRecordPath(fixture.StateRoot), pendingData); err != nil {
		t.Fatal(err)
	}
	if err = recordfile.Publish(base, record.ConfigPath, data); err != nil {
		t.Fatal(err)
	}

	if err = WithBootstrapLock(context.Background(), fixture.StateRoot, func() error {
		return recoverPrivateRecoveryPublication(fixture.StateRoot)
	}); err != nil {
		t.Fatalf("staged legacy recovery publication was not recovered: %v", err)
	}
	got, found, err := recoveryconfig.ReadBinding(fixture.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if !found || !supervisorref.SameSupervisorIdentity(got.Supervisor, record.Supervisor) || got.ConfigSHA256 != record.ConfigSHA256 {
		t.Fatalf("legacy recovery publication was not restored: found=%t record=%+v want=%+v", found, got, record)
	}
	for _, path := range []string{recoverybinding.PendingConfigPath(fixture.StateRoot), recoverybinding.PendingRecordPath(fixture.StateRoot)} {
		if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("legacy recovery publication stage remained at %s: %v", path, err)
		}
	}
}

func TestPrivateRecoveryPublicationReconcilesCommittedPairWithoutStageConfig(t *testing.T) {
	fixture := supervisorfixture.New(t)
	legacy := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	data, err := os.ReadFile(legacy.runtimeBinding.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	record := recoverybinding.Record{
		SchemaVersion: task.SchemaVersion,
		Supervisor:    legacy.Binding(),
		ConfigPath:    recoverybinding.ConfigPath(fixture.StateRoot),
		ConfigSHA256:  taskdigest.ComputeSHA256(data),
	}
	pendingData, err := controlrecord.MarshalCanonical(recoverybinding.Publication{SchemaVersion: task.SchemaVersion, Binding: record})
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	if err = recordfile.Publish(base, record.ConfigPath, data); err != nil {
		t.Fatal(err)
	}
	finalData, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = recordfile.Publish(base, recoverybinding.RecordPath(fixture.StateRoot), finalData); err != nil {
		t.Fatal(err)
	}
	if err = recordfile.Publish(base, recoverybinding.PendingRecordPath(fixture.StateRoot), pendingData); err != nil {
		t.Fatal(err)
	}
	if err = WithBootstrapLock(context.Background(), fixture.StateRoot, func() error {
		return recoverPrivateRecoveryPublication(fixture.StateRoot)
	}); err != nil {
		t.Fatalf("committed recovery publication was not reconciled: %v", err)
	}
	if _, err = os.Stat(recoverybinding.PendingRecordPath(fixture.StateRoot)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pending recovery journal remained after reconciliation: %v", err)
	}
}

func TestMissingPrivateConfigRefusesRecordedGenerationWithoutMutation(t *testing.T) {
	for _, record := range []string{"daemon identity", "binding", "migration journal", "identity publication", "history", "unreadable binding"} {
		t.Run(record, func(t *testing.T) {
			root, bindings := generationfixture.New(t)
			base := filepath.Join(root, privatepath.SupervisorDirectory)
			if err := provision.LockFile(base, privateTaskObservationLockName); err != nil {
				t.Fatal(err)
			}
			generationfixture.MissingConfig(t, root, bindings, record)
			resolution, err := pathcontext.Current()
			if err != nil {
				t.Fatal(err)
			}
			before := fixturefiles.Tree(t, root)
			_, _, err = ensurePrivateConfigContext(t.Context(), root, resolution, allowPrivateGenerationForTest{}, "")
			if !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || privateRecoveryReason(err) != "state_unreadable" || errors.Is(err, os.ErrNotExist) {
				t.Fatalf("missing config beside %s = %v; want hard state_unreadable refusal", record, err)
			}
			fixturefiles.AssertMissing(t, supervisorroot.ConfigPath(root))
			fixturefiles.AssertMissing(t, bootstraprecord.Path(root))
			if !maps.Equal(before, fixturefiles.Tree(t, root)) {
				t.Fatal("refused config creation changed recorded generation state")
			}
		})
	}
}

func TestMissingPrivateConfigAllowsFreshAndSchemaOnlyBootstrap(t *testing.T) {
	for _, pending := range []bool{false, true} {
		t.Run(map[bool]string{false: "fresh", true: "schema-only retry"}[pending], func(t *testing.T) {
			testMissingPrivateConfigBootstrap(t, pending)
		})
	}
}

func testMissingPrivateConfigBootstrap(t *testing.T, pending bool) {
	t.Helper()
	_, root := rootfixture.Roots(t)
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	if err := provision.Base(base); err != nil {
		t.Fatal(err)
	}
	var bootstrapBefore []byte
	if pending {
		if err := markPrivateBootstrapPending(root); err != nil {
			t.Fatal(err)
		}
		bootstrapBefore = fixturefiles.Read(t, bootstraprecord.Path(root))
	}
	resolution, err := pathcontext.Current()
	if err != nil {
		t.Fatal(err)
	}
	configPath, configBase, err := ensurePrivateConfigContext(t.Context(), root, resolution, allowPrivateGenerationForTest{}, "")
	if err != nil || configPath != supervisorroot.ConfigPath(root) || configBase != base {
		t.Fatalf("fresh/retry config creation failed: path=%q base=%q err=%v", configPath, configBase, err)
	}
	if _, err = configrecord.Read(configPath, base, resolution); err != nil {
		t.Fatal(err)
	}
	record, found, err := bootstraprecord.Read(root)
	if err != nil || !found || record.Restart != nil {
		t.Fatalf("config did not retain schema-only bootstrap ownership: found=%t record=%+v err=%v", found, record, err)
	}
	if pending {
		fixturefiles.AssertUnchanged(t, bootstraprecord.Path(root), bootstrapBefore, true)
	}
}

func TestFreshPrivateConfigRecordsBootstrapIntentBeforePublication(t *testing.T) {
	fixture := supervisorfixture.New(t)
	resolution, err := pathcontext.Current()
	if err != nil {
		t.Fatal(err)
	}
	callback := supervisorfixture.InstalledCallback(t, fixture.StateRoot)
	if _, _, err = ensurePrivateConfigContext(t.Context(), fixture.StateRoot, resolution, allowPrivateGenerationForTest{}, callback); err != nil {
		t.Fatal(err)
	}
	pending, err := PrivateBootstrapPending(fixture.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if !pending {
		t.Fatal("fresh private config was published without bootstrap intent")
	}
	if _, err = BindPrivate(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout, PrivateTerminalEventRunner: callback, DaemonWaitOwner: privateFixtureDaemonWaitOwner(t)}); err != nil {
		t.Fatalf("partial private bootstrap was not recoverable: %v", err)
	}
	pending, err = PrivateBootstrapPending(fixture.StateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if pending {
		t.Fatal("completed private bootstrap retained its pending marker")
	}
}

func TestFreshPrivateConfigUsesCompactDarwinSocketWithinNativeLimit(t *testing.T) {
	stateRoot, resolution := socketfixture.CompactDarwinRoot(t)
	configPath, base, err := ensurePrivateConfigContext(t.Context(), stateRoot, resolution, allowPrivateGenerationForTest{})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := configrecord.Read(configPath, base, resolution)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(base, "s")
	if resolved.SocketPath != want {
		t.Fatalf("socket path = %q, want %q", resolved.SocketPath, want)
	}
	limit, ok := socketpath.Limit("darwin")
	if !ok || len(resolved.SocketPath) > limit {
		t.Fatalf("socket path length = %d, Darwin limit = %d", len(resolved.SocketPath), limit)
	}
	pending, err := PrivateBootstrapPending(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if !pending {
		t.Fatal("fresh compact config was published without bootstrap intent")
	}
}

func TestFreshPrivateConfigRejectsUnrepresentableDarwinSocketBeforePublication(t *testing.T) {
	stateRoot, resolution := socketfixture.DarwinRootAtLength(t, 104)
	if _, _, err := ensurePrivateConfigContext(t.Context(), stateRoot, resolution, allowPrivateGenerationForTest{}); !errors.Is(err, socketpath.ErrTooLong) {
		t.Fatalf("unrepresentable socket error = %v", err)
	}
	if _, err := os.Stat(supervisorroot.ConfigPath(stateRoot)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid config was published: %v", err)
	}
	pending, err := PrivateBootstrapPending(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if pending {
		t.Fatal("invalid config published bootstrap intent")
	}
}

func TestExistingValidPrivateConfigRemainsByteIdentical(t *testing.T) {
	stateRoot, resolution := socketfixture.CompactDarwinRoot(t)
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := provision.Base(base); err != nil {
		t.Fatal(err)
	}
	if err := markPrivateBootstrapPending(stateRoot); err != nil {
		t.Fatal(err)
	}
	source := managedconfig.YAML(base, filepath.Join(base, "x"))
	configPath := supervisorroot.ConfigPath(stateRoot)
	if err := configrecord.Create(configPath, base, source); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ensurePrivateConfigContext(t.Context(), stateRoot, resolution, allowPrivateGenerationForTest{}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != source {
		t.Fatal("existing valid config bytes changed")
	}
}

func TestPendingPrivateConfigRecoversReplacementVisibleBeforeDirectoryBarrier(t *testing.T) {
	stateRoot, resolution := socketfixture.CompactDarwinRoot(t)
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := provision.Base(base); err != nil {
		t.Fatal(err)
	}
	if err := markPrivateBootstrapPending(stateRoot); err != nil {
		t.Fatal(err)
	}
	configPath := supervisorroot.ConfigPath(stateRoot)
	if err := configrecord.Create(configPath, base, configfixture.ConfigYAML(base)); err != nil {
		t.Fatal(err)
	}
	replacement, err := managedconfig.ForResolution(base, resolution)
	if err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(base, ".interrupted-config")
	if err = os.WriteFile(stage, []byte(replacement), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(stage, configPath); err != nil {
		t.Fatal(err)
	}

	if _, _, err = ensurePrivateConfigContext(t.Context(), stateRoot, resolution, allowPrivateGenerationForTest{}); err != nil {
		t.Fatalf("visible replacement was not recovered: %v", err)
	}
	resolved, err := configrecord.Read(configPath, base, resolution)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.SocketPath != filepath.Join(base, "s") {
		t.Fatalf("recovered socket path = %q", resolved.SocketPath)
	}
}

func TestConcurrentCompactPrivateConfigBootstrapConverges(t *testing.T) {
	stateRoot, resolution := socketfixture.CompactDarwinRoot(t)
	const callers = 8
	start := make(chan struct{})
	errorsByCaller := make(chan error, callers)
	var wait sync.WaitGroup
	for range callers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			errorsByCaller <- WithBootstrapLock(context.Background(), stateRoot, func() error {
				_, _, err := ensurePrivateConfigContext(t.Context(), stateRoot, resolution, allowPrivateGenerationForTest{})
				return err
			})
		}()
	}
	close(start)
	wait.Wait()
	close(errorsByCaller)
	for err := range errorsByCaller {
		if err != nil {
			t.Fatal(err)
		}
	}
	resolved, err := configrecord.Read(
		supervisorroot.ConfigPath(stateRoot),
		filepath.Join(stateRoot, privatepath.SupervisorDirectory),
		resolution,
	)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.SocketPath != filepath.Join(stateRoot, privatepath.SupervisorDirectory, "s") {
		t.Fatalf("concurrent bootstrap socket path = %q", resolved.SocketPath)
	}
}

func TestIncompletePrivateConfigRepairsOwnedLegacyDarwinPath(t *testing.T) {
	stateRoot, resolution, base, configPath, _ := newIncompletePrivateConfig(t, true, false)
	if err := provision.EnsureRuntime(configPath, base, resolution); !errors.Is(err, socketpath.ErrTooLong) {
		t.Fatalf("legacy config validation = %v", err)
	}

	gotPath, gotBase, err := ensurePrivateConfigContext(t.Context(), stateRoot, resolution, allowPrivateGenerationForTest{})
	if err != nil {
		t.Fatalf("owned incomplete config was not repaired: %v", err)
	}
	if gotPath != configPath || gotBase != base {
		t.Fatalf("repair changed config identity: path=%q base=%q", gotPath, gotBase)
	}
	resolved, err := configrecord.Read(configPath, base, resolution)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.SocketPath != filepath.Join(base, "s") {
		t.Fatalf("repaired socket path = %q", resolved.SocketPath)
	}
	if _, _, err = ensurePrivateConfigContext(t.Context(), stateRoot, resolution, allowPrivateGenerationForTest{}); err != nil {
		t.Fatalf("repaired config was not idempotent: %v", err)
	}
}

func TestIncompletePrivateConfigRepairRefusesAmbiguousState(t *testing.T) {
	for _, test := range []struct {
		name     string
		pending  bool
		changed  bool
		artifact string
	}{
		{name: "missing bootstrap ownership"},
		{name: "changed config", pending: true, changed: true},
		{name: "daemon identity present", pending: true, artifact: "identity"},
		{name: "recovery alias present", pending: true, artifact: "recovery"},
		{name: "migration history present", pending: true, artifact: "history"},
		{name: "compact endpoint present", pending: true, artifact: "endpoint"},
		{name: "runtime state present", pending: true, artifact: "runtime"},
		{name: "data state present", pending: true, artifact: "data"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stateRoot, resolution, base, configPath, source := newIncompletePrivateConfig(t, test.pending, test.changed)
			configfixture.AddIncompleteArtifact(t, stateRoot, base, test.artifact)

			_, _, err := ensurePrivateConfigContext(t.Context(), stateRoot, resolution, allowPrivateGenerationForTest{})
			if !errors.Is(err, socketpath.ErrTooLong) {
				t.Fatalf("unsafe repair was not refused: %v", err)
			}
			got, readErr := os.ReadFile(configPath)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(got) != source {
				t.Fatal("refused repair changed the existing config")
			}
		})
	}
}

func newIncompletePrivateConfig(t *testing.T, pending, changed bool) (string, pathcontext.Context, string, string, string) {
	t.Helper()
	stateRoot, resolution := socketfixture.CompactDarwinRoot(t)
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := provision.Base(base); err != nil {
		t.Fatal(err)
	}
	if pending {
		if err := markPrivateBootstrapPending(stateRoot); err != nil {
			t.Fatal(err)
		}
	}
	source := configfixture.ConfigYAML(base)
	if changed {
		source += "\n"
	}
	configPath := supervisorroot.ConfigPath(stateRoot)
	if err := configrecord.Create(configPath, base, source); err != nil {
		t.Fatal(err)
	}
	return stateRoot, resolution, base, configPath, source
}
