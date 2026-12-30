package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	admissionpreparation "github.com/hishamkaram/delegation-layer/internal/admission/preparation"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	admissionworkspaceruntime "github.com/hishamkaram/delegation-layer/internal/admission/workspaceruntime"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/aliasretirement"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/grouprecovery"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalgroup"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectioncandidate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectiontasks"
	probelog "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/retargetsocket"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulingfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulingreceipt"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	submissiongate "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/submission"
	supervisorsetup "github.com/hishamkaram/delegation-layer/internal/supervisor/setup"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestAdmissionConsumersRecoverLivePublishedInstalledTransport(t *testing.T) {
	for _, consumer := range []string{"managed-workspace", "admission-helper"} {
		for _, authorized := range []bool{false, true} {
			name := "refresh"
			if authorized {
				name = "authorized-passive"
			}
			t.Run(consumer+"/"+name, func(t *testing.T) { testAdmissionConsumerInstalledTransport(t, consumer, authorized) })
		}
	}
}

func testAdmissionConsumerInstalledTransport(t *testing.T, consumer string, authorized bool) {
	t.Helper()
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	initial, initialErr := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, initial, initialErr)
	if initialErr != nil || initial == nil {
		t.Fatalf("initial private admission failed: %v", initialErr)
	}
	active := initial.Binding()
	if closeErr := initial.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	candidate := installedGenerationCandidate(t, store, active)
	if err := os.Remove(active.ClientExecutable); err != nil {
		t.Fatal(err)
	}
	deps.InitialSupervisorExecutable = candidate.ClientExecutable
	deps = withSupervisorProbeRouting(t, deps, owner)
	options := supervisorAdmissionOptions(deps, deps.SupervisorOptions)
	runtime := active
	runtime.ClientExecutable = candidate.ClientExecutable
	if authorized {
		// Passive transport reuse requires a receipt for that exact runtime.
		if err := schedulingfixture.Write(store.Root, runtime, pueue.StagedLaunchCapability{AddStashed: true, EnqueueByID: true}); err != nil {
			t.Fatal(err)
		}
		options.Routing = nil
	}
	activeFiles := generationrecord.Snapshot(t, store.Root)
	receipt := testfile.Read(t, schedulingreceipt.Path(store.Root))
	var client *pueue.Client
	var err error
	if consumer == "managed-workspace" {
		runner := filepath.Join(filepath.Dir(candidate.ClientExecutable), "delegate-run")
		selected, prepared, prepareErr := admissionworkspaceruntime.NewWorkspaceRuntime(options).PrepareManaged(t.Context(), store, runner)
		client, err = prepared, prepareErr
		probefixture.SettleSupervisorProbeTestClient(t, client, err)
		if selected != runner {
			t.Fatalf("managed workspace changed selected runner: got=%q want=%q", selected, runner)
		}
	} else {
		client, err = supervisorsetup.PrepareAdmissionSupervisorContext(t.Context(), supervisorconfig.AdmissionSelection{}, options, store, false, "", true)
		probefixture.SettleSupervisorProbeTestClient(t, client, err)
	}
	if err != nil || client == nil {
		t.Fatalf("public admission consumer refused live installed transport: %v", err)
	}
	if client.Binding() != active || client.RuntimeBinding() != runtime {
		t.Fatalf("public consumer changed published generation or installed transport: binding=%+v runtime=%+v", client.Binding(), client.RuntimeBinding())
	}
	if gateErr := pueue.WithSupervisorLeaseContext(t.Context(), store.Root, func(ctx context.Context) error {
		_, err := submissiongate.SubmissionGate(store.Root)(ctx, client.RuntimeBinding())
		return err
	}); gateErr != nil {
		t.Fatalf("prepared consumer cannot pass actual submission authorization: %v", gateErr)
	}
	if closeErr := client.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	probelog.RequireStarts(t, filepath.Dir(active.ConfigPath), 1)
	generationrecord.RequireUnchanged(t, activeFiles)
	assertAdmissionConsumerRuntimeReceipt(t, store.Root, runtime, receipt, authorized)
}

func assertAdmissionConsumerRuntimeReceipt(t *testing.T, root string, runtime supervisorref.SupervisorRef, receipt []byte, authorized bool) {
	t.Helper()
	got := testfile.Read(t, schedulingreceipt.Path(root))
	if authorized && !bytes.Equal(got, receipt) {
		t.Fatalf("passive consumer rewrote scheduling receipt: got=%s want=%s", got, receipt)
	}
	if recorded, err := supervisorscheduling.OrdinarySchedulingRecorded(root, runtime); err != nil || !recorded {
		t.Fatalf("consumer did not retain runtime scheduling authorization: recorded=%t err=%v", recorded, err)
	}
	if !authorized && bytes.Equal(got, receipt) {
		t.Fatal("resident did not refresh the stale scheduling receipt")
	}
}

// Both admission compositions send a standing submission's stage cleanup
// failure to the invocation's diagnostic channel, naming only the cause
// identity: error text may carry paths and never reaches that line.
func TestAdmissionStageCleanupReachesInvocationDiagnostic(t *testing.T) {
	cause := errors.Join(task.ErrStageCleanup, fmt.Errorf("remove /private/stage/secret-path: %w", errors.New("busy")))
	for name, reporter := range map[string]func(Dependencies) func(error){
		"preparation": func(deps Dependencies) func(error) { return admissionPreparationOptions(deps).ReportStageCleanup },
		"inspection": func(deps Dependencies) func(error) {
			return admissionInspectionOptions(Arguments{}, deps).ReportStageCleanup
		},
	} {
		t.Run(name, func(t *testing.T) {
			var reported []error
			report := reporter(Dependencies{ReportDiagnostic: func(err error) { reported = append(reported, err) }})
			if report == nil {
				t.Fatal("admission composition left ReportStageCleanup unset")
			}
			report(cause)
			if len(reported) != 1 {
				t.Fatalf("diagnostics = %v, want one", reported)
			}
			line := reported[0].Error()
			if !strings.Contains(line, "admission stage cleanup failed") || !strings.Contains(line, "task.ErrStageCleanup") || strings.Contains(line, "secret-path") {
				t.Fatalf("diagnostic = %q, want the stage cleanup identity without error text", line)
			}
		})
	}
}

func TestInspectionAdmissionRejectsStaticCandidateBeforeSupervisorBinding(t *testing.T) {
	tests := []struct {
		name      string
		candidate func(taskspec.TaskRecord, *taskdir.Store) providercandidate.ProfileCandidate
	}{
		{
			name: "candidate directory mismatch",
			candidate: func(request taskspec.TaskRecord, _ *taskdir.Store) providercandidate.ProfileCandidate {
				return inspectioncandidate.Invalid(request, filepath.Join(request.CanonicalCwd, "unexpected"), nil, nil)
			},
		},
		{
			name: "writable state overlap",
			candidate: func(request taskspec.TaskRecord, store *taskdir.Store) providercandidate.ProfileCandidate {
				return inspectioncandidate.Invalid(request, request.CanonicalCwd, []string{store.Root}, nil)
			},
		},
		{
			name: "malformed inspection definition",
			candidate: func(request taskspec.TaskRecord, _ *taskdir.Store) providercandidate.ProfileCandidate {
				definition := &providerinspection.InspectionDefinition{
					Revision:    "",
					Executable:  "relative-helper",
					Directory:   request.CanonicalCwd,
					Environment: []string{},
					OutputLimit: 1024,
					Project: func([]byte) (json.RawMessage, error) {
						return json.RawMessage(`{"eligible":true}`), nil
					},
				}
				return inspectioncandidate.Invalid(request, request.CanonicalCwd, nil, definition)
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := inspectionfixture.NewInspectionStore(t)
			request := inspectionfixture.NewInspectionRequest(t, store)
			candidate := test.candidate(request, store)
			deps := Dependencies{
				ResourceChecker: resourcecheck.Clear(),
				Environment:     os.Environ(),
				PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
					return candidate, nil
				},
				InitialSupervisorExecutable: filepath.Join(t.TempDir(), "missing-pueue"),
			}
			args := Arguments{Values: commandinput.Values{PueueConfig: filepath.Join(t.TempDir(), "missing-pueue.yml")}}
			if _, err := admissionpreparation.Prepare(supervisorAdmissionSelection(args, deps.withCapturedEnvironment()), admissionPreparationOptions(deps), store, request); !errors.Is(err, providercontract.ErrProfileUnavailable) {
				t.Fatalf("static candidate crossed supervisor binding: %v", err)
			}
			inspectiontasks.RequireNone(t, store)
		})
	}
}

func TestMigrateInspectionGroupRecoversAfterPublishedSuccessorCrash(t *testing.T) {
	scenario := newHistoricalInspectionMigrationScenario(t)
	fixture := scenario.fixture
	crashCase := grouprecovery.Crash{
		Transition: fixture.transition(), Legacy: scenario.legacyGroup, Successor: scenario.successorGroup,
		Config: scenario.config, Changed: scenario.changedConfig, Path: scenario.configPath,
		LegacyDir: scenario.legacyDir, Commands: fixture.commandLog,
	}
	crashCase.Inject(t, fixture.store, fixture.component, fixture.predecessorClient, fixture.current)
	crashCase.RequirePending(t, fixture.store)
	crashCase.Replay(t, fixture.store, fixture.current)
}

type historicalInspectionMigrationScenario struct {
	fixture        *historicalSupervisorFixture
	legacyDir      string
	configPath     string
	config         []byte
	changedConfig  []byte
	legacyGroup    grouprecord.GroupRequestRecord
	successorGroup grouprecord.GroupRequestRecord
}

func newHistoricalInspectionMigrationScenario(t *testing.T) *historicalInspectionMigrationScenario {
	t.Helper()
	fixture := newHistoricalSupervisorFixturePaths(t)
	_, legacyDir := prepareHistoricalSupervisorExecutables(t, fixture)
	fixture.options = historicalpair.Options()
	prepareHistoricalSupervisorTask(t, fixture, filepath.Join(filepath.Dir(fixture.root), "workspace"))

	historicalgroup.Open(t, fixture.store, fixture.predecessor)
	legacyGroup, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), fixture.store)
	if err != nil || migrated {
		t.Fatalf("fixture did not retain predecessor group head: migrated=%t err=%v", migrated, err)
	}
	configPath := supervisorroot.ConfigPath(fixture.root)
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	predecessorWaits := fixture.component.DaemonWaits()
	// Keep A's original shutdown client usable until its actual Wait closes.
	t.Cleanup(func() {
		if componentfixture.Closed(predecessorWaits) {
			return
		}
		if restoreErr := os.WriteFile(configPath, config, 0o600); restoreErr != nil {
			t.Error(restoreErr)
		}
	})
	changedConfig := retargetsocket.Config(t, config, fixture.predecessor)
	if err = os.WriteFile(configPath, changedConfig, 0o600); err != nil {
		t.Fatal(err)
	}
	var successor *pueue.Client
	err = pueue.WithBootstrapLock(t.Context(), fixture.root, func() error {
		var prepareErr error
		successor, prepareErr = pueue.PreparePrivateForMigrationWithLock(t.Context(), fixture.clientB, fixture.daemonB, fixture.root, fixture.component.SetupOptions(fixture.options))
		fixture.component.OwnClient(successor, prepareErr)
		return prepareErr
	})
	if err != nil {
		t.Fatalf("prepare successor supervisor: %v", err)
	}
	fixture.current = successor
	fixture.successor = successor.Binding()
	successorGroup := legacyGroup
	successorGroup.Supervisor = fixture.successor
	return &historicalInspectionMigrationScenario{
		fixture:        fixture,
		legacyDir:      legacyDir,
		configPath:     configPath,
		config:         config,
		changedConfig:  changedConfig,
		legacyGroup:    legacyGroup,
		successorGroup: successorGroup,
	}
}

func TestEnsureInspectionGroupRetiresCompletedRecoveryAlias(t *testing.T) {
	fixture := newHistoricalSupervisorFixture(t, false)
	aliasretirement.Prepare(t, fixture.store, fixture.transition(), fixture.predecessorClient, fixture.statusPath)
	aliasretirement.RequirePending(t, fixture.store, fixture.transition())
	aliasretirement.Reconcile(t, fixture.store, fixture.current)
	aliasretirement.RequireRetired(t, fixture.store, fixture.transition())
}

func TestEstablishedInspectionGroupSharesSupervisorGeneration(t *testing.T) {
	store, _, supervisor := newSupervisorProbeTestFixture(t)
	group, err := inspectiongroup.OpenGroup(store, supervisor.Binding())
	if err != nil {
		t.Fatal(err)
	}
	snapshot := queuestatus.QueueSnapshot{Groups: map[string]queuestatus.Group{
		group.Name(): {Status: "Running", ParallelTasks: 1},
	}}
	if observeErr := group.Observe(snapshot); observeErr != nil {
		t.Fatal(observeErr)
	}
	if closeErr := group.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}

	locked := make(chan struct{})
	release := make(chan struct{})
	leaseDone := make(chan error, 1)
	leaseContext, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	go func() {
		leaseDone <- pueue.WithSupervisorLease(leaseContext, store.Root, func() error {
			close(locked)
			<-release
			return nil
		})
	}()
	t.Cleanup(func() {
		close(release)
		if leaseErr := <-leaseDone; leaseErr != nil {
			t.Error(leaseErr)
		}
	})
	select {
	case <-locked:
	case <-time.After(hanglimit.Duration):
		t.Fatal("fixture did not acquire shared supervisor lease")
	}
	if ensureErr := supervisorgroup.EnsureInspectionGroup(store, supervisor, 5*time.Second); ensureErr != nil {
		t.Fatalf("healthy group readiness required an exclusive transition: %v", ensureErr)
	}
	if ensureErr := supervisorgroup.EnsureInspectionGroupWithoutMigrationContext(t.Context(), store, supervisor, 5*time.Second); ensureErr != nil {
		t.Fatalf("same-generation continuation required an exclusive transition: %v", ensureErr)
	}
}
