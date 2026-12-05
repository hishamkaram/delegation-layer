package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	supervisorcore "github.com/hishamkaram/delegation-layer/internal/supervisor"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/inspection"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestAdmissionConsumersAutoHandoffExternalInspectionJournal(t *testing.T) {
	for _, test := range []struct {
		name string
		run  func(*testing.T, *taskdir.Store, Dependencies, task.SupervisorRef)
	}{
		{name: "dispatch", run: runExternalHandoffDispatchAdmission},
		{name: "models", run: runExternalHandoffModelsAdmission},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, deps, current, legacy, externalLog, externalBefore, requestBefore := newAdmissionExternalHandoffFixture(t)
			test.run(t, store, deps, current)
			assertAdmissionExternalHandoff(t, store, legacy, current, externalLog, externalBefore, requestBefore)
		})
	}
}

func TestAdmissionHandoffUsesPublishedPrivateOwnerWhenWarm(t *testing.T) {
	store, deps, initial, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	prepared, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	if err != nil || prepared == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", prepared, err)
	}
	privateBinding := prepared.Binding()
	if closeErr := prepared.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if privateBinding != initial.Binding() {
		t.Fatalf("initial admission changed the published private owner: got=%+v want=%+v", privateBinding, initial.Binding())
	}

	_, legacy, externalLog := newExternalInspectionHandoffFixture(t, store)
	externalCalls := readSupervisorProbeTestFile(t, externalLog)
	requestPath := filepath.Join(store.Root, "inspection-group", "request.json")
	requestBefore := readSupervisorProbeTestFile(t, requestPath)

	admitted, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	if err != nil || admitted == nil {
		t.Fatalf("warm private admission did not hand off the external journal: client=%v err=%v", admitted, err)
	}
	t.Cleanup(func() {
		if closeErr := admitted.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if admitted.Binding() != privateBinding {
		t.Fatalf("warm handoff selected a different private owner: got=%+v want=%+v", admitted.Binding(), privateBinding)
	}
	assertSupervisorProbeTestFile(t, externalLog, externalCalls)
	assertSupervisorProbeTestFile(t, requestPath, requestBefore)
	assertExternalHandoffHead(t, store, legacy, privateBinding)
}

func TestAdmissionHandoffBootstrapsExternalOnlyRoot(t *testing.T) {
	store, deps, owner := newColdSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	_, legacy, externalLog := newExternalInspectionHandoffFixture(t, store)
	externalCalls := readSupervisorProbeTestFile(t, externalLog)

	privateBase := filepath.Join(store.Root, ".supervisor")
	if len(owner.daemonWaits()) != 0 {
		t.Fatal("cold target already started a daemon")
	}
	if _, err := os.Stat(privateBase); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("external-only fixture already contains private state: %v", err)
	}

	admitted, err := supervisorcore.PrepareAdmissionSupervisorContext(t.Context(), supervisorAdmissionSelection(Arguments{}, deps.withCapturedEnvironment()), supervisorAdmissionOptions(deps, deps.SupervisorOptions), store, false, "", true)
	if err != nil || admitted == nil {
		t.Fatalf("external-only dispatch admission failed: client=%v err=%v", admitted, err)
	}
	t.Cleanup(func() {
		if closeErr := admitted.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	published, found, err := pueue.ReadPrivateSupervisorBinding(store.Root)
	if err != nil || !found {
		t.Fatalf("external-only admission did not publish a private owner: found=%t err=%v", found, err)
	}
	if published != admitted.Binding() {
		t.Fatalf("external-only admission published a different owner: got=%+v want=%+v", published, admitted.Binding())
	}
	complete, err := pueue.PrivateSupervisorMigrationComplete(store.Root, published)
	if err != nil || !complete {
		t.Fatalf("external-only private owner is incomplete: complete=%t err=%v", complete, err)
	}
	assertExternalHandoffHead(t, store, legacy, published)
	assertSupervisorProbeTestDaemonStartCount(t, privateBase, 1)
	assertSupervisorProbeTestFile(t, externalLog, externalCalls)
}

func TestAdmissionHandoffRefusesPrivateInspectionMigration(t *testing.T) {
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	prepared, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	if err != nil || prepared == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", prepared, err)
	}
	privateBinding := prepared.Binding()
	if closeErr := prepared.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	legacy := privateBinding
	legacy.ConfigDigest = task.ComputeSHA256([]byte("private-legacy-config"))
	legacy.ResolvedConfigSHA256 = task.ComputeSHA256([]byte("private-legacy-resolved-config"))
	legacy.Endpoint = "unix:" + filepath.Join(store.Root, ".supervisor", "run", "private-legacy.sock")
	openHistoricalInspectionGroup(t, store, legacy)

	admitted, err := supervisorcore.PrepareAdmissionSupervisorContext(t.Context(), supervisorAdmissionSelection(Arguments{}, deps.withCapturedEnvironment()), supervisorAdmissionOptions(deps, deps.SupervisorOptions), store, false, "", true)
	if admitted != nil {
		t.Cleanup(func() {
			if closeErr := admitted.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	if err == nil {
		t.Fatal("private inspection migration was admitted automatically")
	}
	if errors.Is(err, supervisorcore.ErrExternalInspectionHandoffRequired) {
		t.Fatalf("private inspection migration took the external handoff path: %v", err)
	}
	head, migrated, readErr := inspection.ReadGroupHead(t.Context(), store)
	if readErr != nil || migrated || head.Supervisor != legacy {
		t.Fatalf("refused private migration changed the journal: head=%+v migrated=%t err=%v", head, migrated, readErr)
	}
}

func TestAdmissionHandoffConcurrentCallersElectOneOwner(t *testing.T) {
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	_, legacy, externalLog := newExternalInspectionHandoffFixture(t, store)
	externalCalls := readSupervisorProbeTestFile(t, externalLog)

	clients := prepareSupervisorProbeAdmissions(t, store, deps, 16)
	for _, client := range clients {
		if client.Binding() != current.Binding() {
			t.Fatalf("concurrent handoff selected a different private owner: got=%+v want=%+v", client.Binding(), current.Binding())
		}
		if closeErr := client.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	assertExternalHandoffHead(t, store, legacy, current.Binding())
	assertSupervisorProbeTestFile(t, externalLog, externalCalls)
	assertSupervisorProbeTestDaemonStartCount(t, filepath.Dir(current.Binding().ConfigPath), 1)
}

func runExternalHandoffDispatchAdmission(t *testing.T, store *taskdir.Store, deps Dependencies, _ task.SupervisorRef) {
	t.Helper()
	admitted, err := supervisorcore.PrepareAdmissionSupervisorContext(t.Context(), supervisorAdmissionSelection(Arguments{}, deps.withCapturedEnvironment()), supervisorAdmissionOptions(deps, deps.SupervisorOptions), store, false, "", true)
	if err != nil || admitted == nil {
		t.Fatalf("dispatch admission failed to hand off the external journal: client=%v err=%v", admitted, err)
	}
	t.Cleanup(func() {
		if closeErr := admitted.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
}

func runExternalHandoffModelsAdmission(t *testing.T, store *taskdir.Store, deps Dependencies, current task.SupervisorRef) {
	t.Helper()
	deps.RunnerExecutable = current.ClientExecutable
	_, admitted, _, err := prepareModelDiscoverySupervisor(Arguments{}, deps, store, commonprovider.ProfileCandidate{})
	if err != nil || admitted == nil {
		t.Fatalf("models admission failed to hand off the external journal: client=%v err=%v", admitted, err)
	}
	t.Cleanup(func() {
		if closeErr := admitted.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
}

func newAdmissionExternalHandoffFixture(t *testing.T) (*taskdir.Store, Dependencies, task.SupervisorRef, inspection.GroupRequestRecord, string, []byte, []byte) {
	t.Helper()
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	_, legacy, externalLog := newExternalInspectionHandoffFixture(t, store)
	requestPath := filepath.Join(store.Root, "inspection-group", "request.json")
	return store, deps, current.Binding(), legacy, externalLog, readSupervisorProbeTestFile(t, externalLog), readSupervisorProbeTestFile(t, requestPath)
}

func assertAdmissionExternalHandoff(t *testing.T, store *taskdir.Store, legacy inspection.GroupRequestRecord, current task.SupervisorRef, externalLog string, externalBefore, requestBefore []byte) {
	t.Helper()
	assertExternalHandoffHead(t, store, legacy, current)
	assertSupervisorProbeTestFile(t, externalLog, externalBefore)
	requestPath := filepath.Join(store.Root, "inspection-group", "request.json")
	assertSupervisorProbeTestFile(t, requestPath, requestBefore)
}

func TestAuthorizedUpgradeAdmissionDoesNotRecommendManualMigration(t *testing.T) {
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	testsupport.WriteUpgradeDrain(t, store, current.Binding())
	authorizeAdmissionTestUpgrade(t, store, owner, deps.SupervisorOptions)
	journalPath := filepath.Join(store.Root, ".supervisor", "bootstrap.pending")
	journal := readSupervisorProbeTestFile(t, journalPath)
	t.Cleanup(func() {
		assertSupervisorProbeTestFile(t, journalPath, journal)
		assertAppInspectionNoOrdinaryTasks(t, store)
	})

	cwd := testsupport.CanonicalTempDir(t)
	runner := filepath.Join(testsupport.CanonicalTempDir(t), "delegate-run")
	writeRunnerFixture(t, runner, "runner")
	deps.Catalog, deps.RunnerExecutable = modelsFailureCatalog(t, cwd, nil), runner
	deps.PrepareCandidate = commonprovider.ReadyCandidate(func(req task.TaskRecord) (commonprovider.PreparedProfile, error) {
		return appInspectionPreparedProfile(req, cwd, nil), nil
	})
	brief := filepath.Join(cwd, "brief.txt")
	writeAppTestFile(t, brief, []byte("This task must not be admitted."))
	for _, command := range []struct {
		name     string
		args     []string
		wantExit int
	}{
		{name: "dispatch", wantExit: 2, args: []string{"dispatch", "--provider", config.ProviderFixture, "--cwd", cwd, "--brief", brief, "--permission", "read-only", "--budget", "1m", "--root", store.Root}},
		{name: "models", wantExit: 1, args: modelsFixtureArgs(store.Root, cwd)},
	} {
		t.Run(command.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			var response Response
			exit := Run(append(command.args, "--json"), &stdout, &stderr, deps)
			if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
				t.Fatalf("exit=%d stdout=%s stderr=%s: %v", exit, &stdout, &stderr, err)
			}
			t.Logf("exit=%d failure=%+v task_record=%q", exit, response.Failure, response.TaskRecord)
			if exit != command.wantExit || response.Failure == nil || response.Failure.Code != "supervisor_setup_failed" || response.Failure.Stage != "start-supervisor" {
				t.Fatalf("command did not reach supervisor admission: %s", &stdout)
			}
			if command.name == "dispatch" && response.TaskRecord != "not_created" {
				t.Fatalf("upgrade refusal lost the dispatch creation outcome: %s", &stdout)
			}
			if response.Failure.NextAction != "stop_and_report" || response.Failure.RecoveryCommand != "" {
				t.Fatalf("retained installation upgrade recommended recovery outside the operation: %s", &stdout)
			}
		})
	}
}

func authorizeAdmissionTestUpgrade(t *testing.T, store *taskdir.Store, owner *componentSupervisorFixture, options pueue.Options) {
	t.Helper()
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	op := pueue.UpgradeOperationID("upgrade-v1:" + strings.Repeat("9", 32))
	err = pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		authorizedOptions := componentPublicationOptions(t, store.Root, owner, options)
		authorizedOptions.PrivateMigrationAuthorizer = authorizePrivateMigrationQueue
		if _, advanceErr := pueue.AdvancePrivateUpgradeDrainWithLock(ctx, pin, op, authorizedOptions); advanceErr != nil {
			return advanceErr
		}
		_, authorizeErr := pueue.AuthorizePrivateUpgradeCompletionWithLock(ctx, pin, op, authorizedOptions)
		return authorizeErr
	})
	if err != nil {
		t.Fatalf("authorize fixture upgrade: %v", err)
	}
	observation, found, err := pueue.ObservePrivateUpgrade(t.Context(), pin, op)
	if err != nil || !found || observation.Phase != pueue.UpgradeAuthorized {
		t.Fatalf("fixture upgrade was not authorized: found=%t observation=%+v err=%v", found, observation, err)
	}
}
