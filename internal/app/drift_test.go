package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalstate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/retargetsocket"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"
	statusfixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// newPublishedConfigDriftFixture publishes the predecessor pair with the
// canonical queue authorizer, stashes its task row, and retargets the private
// config endpoint under the transition lock, as the canonical upgrade does.
func newPublishedConfigDriftFixture(t *testing.T) *historicalSupervisorFixture {
	t.Helper()
	fixture := newHistoricalSupervisorFixturePaths(t)
	workspace, _ := prepareHistoricalSupervisorExecutables(t, fixture)
	fixture.options = historicalpair.Options()
	prepareHistoricalSupervisorTask(t, fixture, workspace)
	fixture.options.PrivateMigrationAuthorizer = migrationqueue.Authorize
	generationrecord.WriteGroup(t, fixture.store, fixture.predecessor)
	runnerqueue.Stashed(t, fixture.statusPath, fixture.req.RootID, fixture.req.TaskID, 7)
	configPath := supervisorroot.ConfigPath(fixture.root)
	original := testfile.Read(t, configPath)
	predecessorWaits := fixture.component.DaemonWaits()
	// A live predecessor needs its original config for supported shutdown.
	// A completed predecessor Wait leaves the successor's config authoritative.
	t.Cleanup(func() {
		if componentfixture.Closed(predecessorWaits) {
			return
		}
		if err := os.WriteFile(configPath, original, 0o600); err != nil {
			t.Error(err)
		}
	})
	err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(context.Context) error {
		data, readErr := os.ReadFile(configPath)
		if readErr != nil {
			return readErr
		}
		return os.WriteFile(configPath, retargetsocket.Config(t, data, fixture.predecessor), 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}

func publishedPairIdentityFiles(t *testing.T, root string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	for _, name := range []string{"supervisor.identity.json", "daemon.identity.json"} {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(supervisorroot.ConfigPath(root)), name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = data
	}
	return files
}

// Explicit migration owns a published pair whose verified executables are
// unchanged but whose config endpoint was retargeted. With a stashed row it
// is blocked by the queue authorizer, keeping the row and the published
// identities; after the row drains the same command commits the successor.
func TestExplicitMigrationOwnsPublishedConfigDrift(t *testing.T) {
	t.Parallel()
	fixture := newPublishedConfigDriftFixture(t)
	predecessorWaits := fixture.component.DaemonWaits()
	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	identities := publishedPairIdentityFiles(t, fixture.root)
	status := testfile.Read(t, fixture.statusPath)
	blocked := supervisorMigrate(fixture.root, deps, statusfixture.MigrationResponse())
	control := blocked.response.SupervisorControl
	if blocked.code != 1 || control.State != "blocked" || control.ActiveWork != "present" || control.NextAction != "wait_for_legacy_work" || !errors.Is(blocked.err, pueue.ErrPrivateSupervisorMigrationBusy) {
		t.Fatalf("config drift with a stashed row: code=%d control=%+v err=%v", blocked.code, control, blocked.err)
	}
	assertConfigDriftPredecessorRetained(t, fixture, identities, status)
	assertConfigDriftPublicConsumers(t, fixture)
	assertConfigDriftPredecessorRetained(t, fixture, identities, status)
	drained := `{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":0},"delegation-inspection-` + fixture.store.RootID + `":{"status":"Running","parallel_tasks":1}}}`
	if err := os.WriteFile(fixture.statusPath, []byte(drained), 0o600); err != nil {
		t.Fatal(err)
	}
	closeHistoricalMigrationGhostTaskData(t, fixture)
	migrated := supervisorMigrate(fixture.root, deps, statusfixture.MigrationResponse())
	if migrated.code != 0 || migrated.err != nil || migrated.response.SupervisorControl.State != "migrated" {
		t.Fatalf("drained config-drift migration: code=%d control=%+v err=%v", migrated.code, migrated.response.SupervisorControl, migrated.err)
	}
	assertConfigDriftSuccessor(t, fixture)
	ctx, cancel := supervisortimeout.ControlContextWithParent(t.Context(), fixture.options)
	defer cancel()
	if err := componentfixture.Await(ctx, predecessorWaits); err != nil {
		t.Fatal(err)
	}
}

// A blocked migration keeps the published binding and identities, the exact
// stashed row, and the running predecessor.
func assertConfigDriftPredecessorRetained(t *testing.T, fixture *historicalSupervisorFixture, identities map[string][]byte, status []byte) {
	t.Helper()
	published, found, err := bindingrecord.Read(fixture.root)
	if err != nil || !found || published != fixture.predecessor {
		t.Fatalf("blocked migration changed the published binding: %+v found=%t err=%v", published, found, err)
	}
	for name, data := range publishedPairIdentityFiles(t, fixture.root) {
		if !bytes.Equal(data, identities[name]) {
			t.Fatalf("blocked migration rewrote %s", name)
		}
	}
	if after := testfile.Read(t, fixture.statusPath); !bytes.Equal(after, status) {
		t.Fatal("blocked migration changed the stashed row")
	}
	if commands := string(testfile.Read(t, fixture.commandLog)); strings.Contains(commands, "shutdown") || strings.Contains(commands, "kill") {
		t.Fatalf("blocked migration stopped the predecessor: %q", commands)
	}
}

func assertConfigDriftSuccessor(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	successor, found, err := bindingrecord.Read(fixture.root)
	if err != nil || !found {
		t.Fatalf("successor not published: found=%t err=%v", found, err)
	}
	config := testfile.Read(t, successor.ConfigPath)
	if successor == fixture.predecessor || successor.Endpoint != "unix:"+retargetsocket.Path(t, fixture.predecessor) || successor.ConfigDigest != taskdigest.ComputeSHA256(config) || successor.ClientExecutable != fixture.clientB || successor.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || successor.ClientSHA256 != "" || successor.DaemonSHA256 != "" {
		t.Fatalf("successor does not bind the drifted config and installed client: %+v", successor)
	}
}

// Callers other than explicit migration keep the exact strict refusal for
// the same drifted state: saved reconciliation and admission preparation.
func TestPublishedConfigDriftKeepsStrictRefusalOutsideMigration(t *testing.T) {
	fixture := newPublishedConfigDriftFixture(t)
	identities := publishedPairIdentityFiles(t, fixture.root)
	want := "published private supervisor pair cannot be recovered"
	var admitted *pueue.Client
	admission := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		var prepareErr error
		admitted, prepareErr = supervisorprivateadmission.PreparePrivateAdmissionTransition(ctx, installation.ExecutableLookup{InitialExecutable: fixture.clientB}, fixture.store, fixture.options)
		return prepareErr
	})
	if admitted != nil {
		t.Fatalf("admission bound a drifted published pair: %+v", admitted.Binding())
	}
	for name, err := range map[string]error{"admission": admission} {
		if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) || !errors.Is(err, queueprotocol.ErrBinding) || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s lost its strict refusal: %v", name, err)
		}
	}
	for name, data := range publishedPairIdentityFiles(t, fixture.root) {
		if !bytes.Equal(data, identities[name]) {
			t.Fatalf("strict refusal rewrote %s", name)
		}
	}
}

// In the same blocked, endpoint-retargeted, prepared state, the public status
// command observes the saved task through its validated recovery alias, and a
// public dispatch is refused with migration guidance before any task record.
// Neither consumer changes task bytes, the journal, the alias, the daemon
// start log or the PID file, and alias retirement stays refused.
func assertConfigDriftPublicConsumers(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	assertConfigDriftPreparedJournal(t, fixture)
	assertConfigDriftReserializedAlias(t, fixture)
	durable := configDriftDurableFiles(t, fixture)
	before := snapshotConfigDriftFiles(t, durable)
	assertConfigDriftStatusObserved(t, fixture)
	assertConfigDriftDispatchRefused(t, fixture)
	assertConfigDriftAliasRetirementRefused(t, fixture)
	fixture.evidence().Require(t, fixture.td)
	if after := snapshotConfigDriftFiles(t, durable); !reflect.DeepEqual(after, before) {
		t.Fatal("public consumers changed task bytes, the journal, the alias, daemon starts or the PID file")
	}
}

// Status reports the exact receipted stashed row through the alias.
func assertConfigDriftStatusObserved(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	previousObserver := fixture.options.Observer
	commands := observePhaseStatusCommands(fixture)
	defer func() { fixture.options.Observer = previousObserver }()
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = fixture.clientA
	deps = withSupervisorProbeRouting(t, deps, fixture.component)
	code, stdout, _, status := runHistoricalSupervisorCommandWithDependencies(t, []string{"status", fixture.req.TaskID, "--root", fixture.root, "--json"}, deps)
	t.Logf("status exit=%d json=%s", code, stdout)
	row := status.Supervisor
	if code != 0 || status.TaskID != fixture.req.TaskID || status.Admission != task.AdmissionAdmitted.String() || status.Liveness != task.LivenessRunning.String() || status.Error != "" {
		t.Fatalf("status of the saved task in the drifted state: exit=%d json=%s", code, stdout)
	}
	if !historicalcommand.Matches(row, 7) || row.State != "stashed" {
		t.Fatalf("status did not match the receipted stashed row: json=%s", stdout)
	}
	assertObservationPhaseNoMutation(t, commands())
}

func assertConfigDriftDispatchRefused(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	code, dispatched := runConfigDriftDispatch(t, fixture)
	t.Logf("dispatch exit=%d json=%s", code, dispatched.raw)
	failure := dispatched.response.Failure
	if code != 2 || dispatched.response.TaskRecord != "not_created" || dispatched.response.TaskID == "" || failure == nil {
		t.Fatalf("dispatch in the drifted state: exit=%d json=%s", code, dispatched.raw)
	}
	if failure.Code != "supervisor_upgrade_required" || failure.Stage != "start-supervisor" || failure.NextAction != "run_supervisor_migrate" {
		t.Fatalf("dispatch lost its migration guidance: %+v", failure)
	}
	if _, err := os.Stat(filepath.Join(fixture.root, "tasks", dispatched.response.TaskID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused dispatch created a task: %v", err)
	}
}

type configDriftDispatch struct {
	response controlresponse.Envelope
	raw      []byte
}

// runConfigDriftDispatch uses the canonical preflight provider fixture; its
// brief and working directory live outside the state root.
func runConfigDriftDispatch(t *testing.T, fixture *historicalSupervisorFixture) (int, configDriftDispatch) {
	t.Helper()
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = fixture.clientA
	deps = withSupervisorProbeRouting(t, deps, fixture.component)
	provider := preflightcase.Fixture{Root: fixture.root, Cwd: fixturepaths.CanonicalTempDir(t)}
	deps.Catalog = preflightcase.Catalog(t, provider.Candidate)
	deps.RunnerExecutable = applaunch.Executable(t)
	deps.PublisherVersion = "config-drift-test"
	brief := filepath.Join(provider.Cwd, "brief.md")
	if err := os.WriteFile(brief, []byte("must not create a task while the published config drifted"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run([]string{
		"--root", fixture.root, "dispatch", "--provider", "fixture:preflight",
		"--cwd", provider.Cwd, "--brief", brief, "--runner", deps.RunnerExecutable,
		"--permission", "read-only", "--budget", "1m", "--json",
	}, &stdout, &stderr, deps)
	raw := append([]byte(nil), stdout.Bytes()...)
	return code, configDriftDispatch{response: historicalcommand.Decode(t, raw, stderr.Bytes(), code), raw: raw}
}

func snapshotConfigDriftFiles(t *testing.T, paths []string) map[string]string {
	t.Helper()
	snapshot := map[string]string{}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			snapshot[path] = "<absent>"
		case err != nil:
			t.Fatal(err)
		default:
			snapshot[path] = string(data)
		}
	}
	return snapshot
}

// configDriftRecoveryAlias mirrors the private recovery alias record.
type configDriftRecoveryAlias struct {
	SchemaVersion int                         `json:"schema_version"`
	Supervisor    supervisorref.SupervisorRef `json:"supervisor"`
	ConfigPath    string                      `json:"config_path"`
	ConfigSHA256  string                      `json:"config_sha256"`
}

func configDriftAliasPaths(root string) (string, string) {
	base := filepath.Dir(supervisorroot.ConfigPath(root))
	return filepath.Join(base, "legacy-supervisor.json"), filepath.Join(base, "legacy-pueue.yml")
}

// The blocked migration prepared the exact predecessor-to-successor journal
// and has not recorded any predecessor stop progress.
func assertConfigDriftPreparedJournal(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	var journal generationrecord.MigrationRecord
	historicalstate.Read(t, filepath.Join(fixture.root, ".supervisor", "migration.json"), &journal)
	config := testfile.Read(t, supervisorroot.ConfigPath(fixture.root))
	daemonB := fixturepaths.CanonicalPath(t, fixture.daemonB)
	successor := journal.Successor
	if journal.Legacy != generationrecord.IdentityFor(fixture.predecessor) {
		t.Fatalf("journal predecessor = %+v, want %+v", journal.Legacy, fixture.predecessor)
	}
	if successor.ConfigPath != supervisorroot.ConfigPath(fixture.root) || successor.ConfigDigest != taskdigest.ComputeSHA256(config) || successor.Endpoint != "unix:"+retargetsocket.Path(t, fixture.predecessor) || successor.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || successor.Executable != daemonB || successor.SHA256 != "" {
		t.Fatalf("journal successor does not select the drifted config and installed daemon: %+v", successor)
	}
	if journal.LegacyPID != 0 || journal.LegacyProcessStart != "" || journal.LegacyShutdownRequested || journal.LegacyShutdownDispatched || journal.LegacyStopped {
		t.Fatalf("blocked journal recorded predecessor stop progress: %+v", journal)
	}
}

// The alias names the original predecessor, but its own bytes are a
// reserialized copy: the raw digest differs from the predecessor's original
// config digest, so only the effective-config proof can match them.
func assertConfigDriftReserializedAlias(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	recordPath, configPath := configDriftAliasPaths(fixture.root)
	var alias configDriftRecoveryAlias
	historicalstate.Read(t, recordPath, &alias)
	bytes := testfile.Read(t, configPath)
	if alias.Supervisor != fixture.predecessor || alias.ConfigPath != configPath || alias.ConfigSHA256 != taskdigest.ComputeSHA256(bytes) {
		t.Fatalf("alias is not the predecessor bound to its own bytes: %+v", alias)
	}
	if alias.ConfigSHA256 == fixture.predecessor.ConfigDigest {
		t.Fatal("alias holds the original config bytes; the test does not exercise reserialization")
	}
}

// Alias retirement keeps its completion fence: the prepared journal refuses
// retirement even though the predecessor phase is now observable.
func assertConfigDriftAliasRetirementRefused(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		return fixture.predecessorClient.RetirePrivateRecoveryBindingContext(ctx, fixture.root, fixture.predecessor)
	})
	if !errors.Is(err, queueprotocol.ErrBinding) || !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) || !strings.Contains(err.Error(), "not ready to retire its recovery alias") {
		t.Fatalf("prepared drifted journal did not keep the alias retirement fence: %v", err)
	}
}

// configDriftDurableFiles lists every file the public consumers must leave
// byte-identical, including each saved task file.
func configDriftDurableFiles(t *testing.T, fixture *historicalSupervisorFixture) []string {
	t.Helper()
	recordPath, configPath := configDriftAliasPaths(fixture.root)
	paths := []string{filepath.Join(fixture.root, ".supervisor", "migration.json"), recordPath, configPath, fixture.daemonStartLog, filepath.Join(fixture.root, ".supervisor", "run", "pueue.pid")}
	err := filepath.WalkDir(fixture.td.Dir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr == nil && entry.Type().IsRegular() {
			paths = append(paths, path)
		}
		return walkErr
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}
