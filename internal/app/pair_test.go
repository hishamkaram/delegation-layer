package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	doctorfixture "github.com/hishamkaram/delegation-layer/internal/app/doctor/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicallifetime"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	probeprogram "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/program"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/restartintent"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulingreceipt"
	statusfixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturepair "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/pair"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	supervisorfixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestSupervisorStatusRecommendsInstalledPairHandoff(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "present recorded pair", true: "deleted recorded pair"}[missing], func(t *testing.T) {
			fixture := newHistoricalInstallationMigrationFixture(t, missing)
			prepareClosedHistoricalStatusFixture(t, fixture)
			assertInstalledPairHandoff(t, fixture, missing)
		})
	}
}

func prepareClosedHistoricalStatusFixture(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	// These positive status cases model closed journal DATA. Global historical
	// fixtures keep unknown lifetime evidence for refusal and recovery tests.
	historicallifetime.Record(t, fixture.td)
	requireSupervisorFixtureClosed(t, fixture.store, fixture.td)
}

func requireSupervisorFixtureClosed(t *testing.T, store *taskdir.Store, td *taskdir.TaskDir) {
	t.Helper()
	evidence, err := lifetimeread.LoadEvidence(t.Context(), td)
	if err != nil {
		t.Fatal(err)
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil || !closure.Closed() {
		t.Fatalf("fixture lifetime DATA is not closed: closure=%+v err=%v", closure, err)
	}
	observed, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || observed.Proof == nil {
		t.Fatalf("fixture closure DATA has no canonical observation: observation=%+v err=%v", observed, err)
	}
}

func assertInstalledPairHandoff(t *testing.T, fixture *historicalSupervisorFixture, missing bool) {
	t.Helper()
	result := supervisorStatus(fixture.root, fixture.dependencies(), supervisorview.New("status"))
	if result.code != 0 || result.err != nil {
		t.Fatalf("advisory observation failed: control=%+v err=%v", result.response.SupervisorControl, result.err)
	}
	control := result.response.SupervisorControl
	if control.NextAction != "run_supervisor_ensure_owner" || control.InstallationBinding == nil {
		t.Fatalf("different installed roles hidden: %+v", control)
	}
	if missing && (control.InstallationBinding.Client.RecordedAvailability != "missing" || control.InstallationBinding.Daemon.RecordedAvailability != "missing") {
		t.Fatalf("deleted pair availability hidden: %+v", control.InstallationBinding)
	}
	encoded, err := json.Marshal(control)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{fixture.clientA, fixture.clientB, fixture.daemonA, fixture.daemonB} {
		if strings.Contains(string(encoded), path) {
			t.Fatalf("control leaked executable path: %s", encoded)
		}
	}
}

func TestDoctorReportsDaemonOnlyBindingMismatchWithoutExec(t *testing.T) {
	selected, recordedBundle := doctorfixture.Bundle(t), doctorfixture.Bundle(t)
	store := inspectionfixture.NewInspectionStore(t)
	binding := supervisorfixturegeneration.ContinuationSupervisorRef(store.Root, taskdigest.ComputeSHA256([]byte("binding-data-fixture")), "unix:"+filepath.Join(store.Root, "metadata.sock"))
	binding.ClientExecutable = filepath.Join(filepath.Dir(selected), "pueue")
	binding.DaemonExecutable = filepath.Join(filepath.Dir(recordedBundle), "pueued")
	generationrecord.WritePrivate(t, store, binding)
	before := supervisorfixturestore.SnapshotStore(t, store.Root)
	report, code := observeDoctor(Arguments{Values: commandinput.Values{Root: store.Root}}, Dependencies{}, selected, nil)
	encoded, err := json.Marshal(report.Supervisor)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	var observation struct {
		Relation string `json:"relation"`
	}
	if err = json.Unmarshal(fields["installation_binding"], &observation); err != nil {
		t.Fatalf("missing binding observation: %s %v", encoded, err)
	}
	if code != 2 || observation.Relation != "different" || report.Supervisor.Liveness != "not_checked" {
		t.Fatalf("daemon mismatch not reported passively: %s code=%d", encoded, code)
	}
	if after := supervisorfixturestore.SnapshotStore(t, store.Root); !maps.Equal(before, after) {
		t.Fatal("doctor changed persisted binding")
	}
	for _, self := range []string{selected, recordedBundle} {
		if _, err = os.Stat(filepath.Join(filepath.Dir(self), "launched")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("doctor executed role: %v", err)
		}
	}
}

func pairFaultReason(err error) string {
	var recovery *recoveryfault.PrivateRecoveryError
	if errors.As(err, &recovery) {
		return recovery.ReasonCode
	}
	return ""
}

// dispatchPairFault runs dispatch admission under the bootstrap lock and
// records the public dispatch failure projection.
func dispatchPairFault(t *testing.T, name string, run func(context.Context) (*pueue.Client, error), root string) error {
	t.Helper()
	var admitted *pueue.Client
	err := pueue.WithBootstrapLockContext(t.Context(), root, func(ctx context.Context) error {
		var prepareErr error
		admitted, prepareErr = run(ctx)
		return prepareErr
	})
	probefixture.SettleSupervisorProbeTestClient(t, admitted, err)
	failure := dispatchfailure.Classify(admissionfailure.WithStage("start-supervisor", err), "not_created")
	t.Logf("%s dispatch: err=%t migration_required=%t reason=%q failure_code=%q next_action=%q", name, err != nil, errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired), pairFaultReason(err), failure.Code, failure.NextAction)
	return err
}

func migratePairFault(t *testing.T, name, root string, deps Dependencies, owner *componentfixture.Owner) commandResult {
	t.Helper()
	result := supervisorMigrate(root, withSupervisorProbeRouting(t, deps, owner), statusfixture.MigrationResponse())
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "supervisor", &result.response, result.err); err != nil {
		t.Fatal(err)
	}
	control := result.response.SupervisorControl
	t.Logf("%s migrate: exit=%d err=%t reason=%q state=%q next_action=%q", name, result.code, result.err != nil, control.ReasonCode, control.State, control.NextAction)
	return result
}

// TestAdmissionReportsUnreadablePairRecords refuses repair while a generation
// record cannot be read, reporting state_unreadable without mutation.
func TestAdmissionReportsUnreadablePairRecords(t *testing.T) {
	for _, record := range []string{"daemon.identity.json", "migration.json"} {
		t.Run(record, func(t *testing.T) {
			store, deps, current := newSupervisorProbeTestFixture(t)
			base := filepath.Dir(current.Binding().ConfigPath)
			if err := os.WriteFile(filepath.Join(base, record), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := supervisorfixturepair.CapturePairFaultWitness(t, base)
			err := dispatchPairFault(t, "unreadable "+record, func(ctx context.Context) (*pueue.Client, error) {
				return supervisorprivateadmission.PreparePrivateAdmissionTransition(ctx, deps.supervisorLookup(), store, deps.SupervisorOptions)
			}, store.Root)
			if pairFaultReason(err) != "state_unreadable" {
				t.Fatalf("unreadable %s was not reported as state_unreadable: %v", record, err)
			}
			supervisorfixturepair.AssertPairFaultWitness(t, base, before)
		})
	}
}

// TestExplicitMigrationReportsUnreadableRecordBesideRestartIntent keeps an
// unreadable migration record visible beside a recorded restart intent. It is
// never a clean transition deferral, and no restart or record change occurs.
func TestExplicitMigrationReportsUnreadableRecordBesideRestartIntent(t *testing.T) {
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	original := current.Binding()
	base := filepath.Dir(original.ConfigPath)
	restartintent.MissingTarget(t, original)
	if err := os.WriteFile(filepath.Join(base, "migration.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := supervisorfixturepair.CapturePairFaultWitness(t, base)
	result := migratePairFault(t, "restart intent with unreadable migration record", store.Root, deps, owner)
	if result.err == nil || result.response.SupervisorControl.ReasonCode != "state_unreadable" {
		t.Fatalf("unreadable migration record was suppressed: %+v %v", result.response.SupervisorControl, result.err)
	}
	supervisorfixturepair.AssertPairFaultWitness(t, base, before)
}

// TestPendingHistoricalRestartStopsPublicConsumersBeforePairSelection keeps
// an installed but never-started B authoritative after A's supported shutdown.
// The future C transport exists, but its missing daemon must not be resolved.
func TestPendingHistoricalRestartStopsPublicConsumersBeforePairSelection(t *testing.T) {
	fixture := newHistoricalSupervisorFixturePaths(t)
	prepareHistoricalSupervisorExecutables(t, fixture)
	fixture.options = historicalpair.Options()
	bindHistoricalSupervisorFixture(t, fixture)
	ctx, cancel := supervisortimeout.ControlContextWithParent(t.Context(), fixture.options)
	defer cancel()
	waits := fixture.component.DaemonWaits()
	if len(waits) != 1 {
		t.Fatalf("predecessor daemon Wait count = %d, want one actual Start", len(waits))
	}
	if err := fixture.component.StopDaemons(ctx, waits); err != nil {
		t.Fatal(err)
	}
	if err := componentfixture.Await(ctx, waits); err != nil {
		t.Fatal(err)
	}
	target := fixture.predecessor
	target.ClientExecutable, target.DaemonExecutable = fixture.clientB, fixture.daemonB
	restartintent.Write(t, fixture.predecessor, target)
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "installation-c", "pueue")
	pid := filepath.Join(fixture.root, ".supervisor", "run", "pueue.pid")
	execfixture.WriteExecutable(t, deps.InitialSupervisorExecutable, historicalpair.Client("C", fixture.readyPath, pid, fixture.statusPath, fixture.commandLog))
	base := filepath.Dir(fixture.predecessor.ConfigPath)
	before := supervisorfixturepair.CapturePairFaultWitness(t, base)
	configBefore := testfile.Read(t, fixture.predecessor.ConfigPath)
	startsBefore := testfile.Read(t, fixture.daemonStartLog)
	if string(startsBefore) != "A\n" {
		t.Fatalf("historical restart fixture started a target: %q", startsBefore)
	}
	consumers := []struct {
		name string
		run  func(*testing.T)
	}{
		{name: "explicit migration", run: func(t *testing.T) {
			result := migratePairFault(t, "present nonready historical restart", fixture.root, deps, fixture.component)
			if result.code != 1 || result.err == nil || result.response.SupervisorControl.ReasonCode != "transition_pending" {
				t.Fatalf("migration displaced pending historical restart: code=%d control=%+v err=%v", result.code, result.response.SupervisorControl, result.err)
			}
		}},
		{name: "admission", run: func(t *testing.T) {
			err := dispatchPairFault(t, "present nonready historical restart", func(ctx context.Context) (*pueue.Client, error) {
				return supervisorprivateadmission.PreparePrivateAdmissionTransition(ctx, deps.supervisorLookup(), fixture.store, fixture.options)
			}, fixture.root)
			if pairFaultReason(err) != "transition_pending" {
				t.Fatalf("admission displaced pending historical restart: %v", err)
			}
		}},
	}
	for _, consumer := range consumers {
		t.Run(consumer.name, func(t *testing.T) {
			consumer.run(t)
			supervisorfixturepair.AssertPairFaultWitness(t, base, before)
			if after := testfile.Read(t, fixture.predecessor.ConfigPath); !bytes.Equal(after, configBefore) {
				t.Fatal("pending historical restart changed config bytes")
			}
			if after := testfile.Read(t, fixture.daemonStartLog); !bytes.Equal(after, startsBefore) {
				t.Fatalf("pending historical restart started another daemon: %q", after)
			}
		})
	}
}

// removePublishedDaemonBehindRetainedPair removes the selected installed
// daemon while its published endpoint stays live.
func removePublishedDaemonBehindRetainedPair(t *testing.T, root string, original supervisorref.SupervisorRef) {
	t.Helper()
	if err := os.Remove(original.DaemonExecutable); err != nil {
		t.Fatal(err)
	}
}

// TestLivePublishedPairWithMissingMemberKeepsConsumerPolicy observes a live
// endpoint whose published daemon member is missing. Admission refreshes
// runtime scheduling; explicit migration retains its existing policy. Neither
// operation restarts the daemon or replaces its launch provenance.
func TestLivePublishedPairWithMissingMemberKeepsConsumerPolicy(t *testing.T) {
	t.Run("admission", func(t *testing.T) {
		store, deps, current := newSupervisorProbeTestFixture(t)
		base := filepath.Dir(current.Binding().ConfigPath)
		removePublishedDaemonBehindRetainedPair(t, store.Root, current.Binding())
		installed := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "installation-c")
		deps.InitialSupervisorExecutable = filepath.Join(installed, "pueue")
		probeprogram.Pair(t, store.RootID, deps.InitialSupervisorExecutable, filepath.Join(installed, "pueued"))
		before := supervisorfixturepair.CapturePairFaultWitness(t, base)
		err := dispatchPairFault(t, "live missing member", func(ctx context.Context) (*pueue.Client, error) {
			return supervisorprivateadmission.PreparePrivateAdmissionTransition(ctx, deps.supervisorLookup(), store, deps.SupervisorOptions)
		}, store.Root)
		if err != nil {
			t.Fatalf("live endpoint could not refresh runtime scheduling: %v", err)
		}
		recorded, recordErr := supervisorscheduling.OrdinarySchedulingRecorded(store.Root, func() supervisorref.SupervisorRef {
			binding := current.Binding()
			binding.DaemonExecutable = filepath.Join(installed, "pueued")
			return binding
		}())
		if recordErr != nil || !recorded {
			t.Fatalf("replacement runtime scheduling was not published: recorded=%t err=%v", recorded, recordErr)
		}
		supervisorfixturepair.AssertPairFaultWitness(t, base, before)
	})
	t.Run("explicit migration", func(t *testing.T) {
		store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
		base := filepath.Dir(current.Binding().ConfigPath)
		removePublishedDaemonBehindRetainedPair(t, store.Root, current.Binding())
		installed := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "installation-c")
		deps.InitialSupervisorExecutable = filepath.Join(installed, "pueue")
		probeprogram.Pair(t, store.RootID, deps.InitialSupervisorExecutable, filepath.Join(installed, "pueued"))
		result := migratePairFault(t, "live missing member", store.Root, deps, owner)
		if result.response.SupervisorControl.ReasonCode == "published_pair_unavailable_live" {
			t.Fatalf("explicit migration stopped at the live endpoint: %+v %v", result.response.SupervisorControl, result.err)
		}
		if starts, err := os.ReadFile(filepath.Join(base, "daemon-started")); err != nil || string(starts) != "started\n" {
			t.Fatalf("explicit migration restarted the live daemon: %q %v", starts, err)
		}
	})
}

// writeConflictingLaunchWitness records a launch witness that names a daemon
// outside the published installation.
func writeConflictingLaunchWitness(t *testing.T, root string, original supervisorref.SupervisorRef) {
	t.Helper()
	witness := generationrecord.IdentityFor(original)
	witness.Executable += "-elsewhere"
	data, err := controlrecord.MarshalCanonical(witness)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(filepath.Dir(original.ConfigPath), "daemon.identity.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestPairIdentityConflictStopsEveryConsumer keeps a reconciliation fault
// visible to admission and explicit migration alike: neither consumer's
// deferral policy may absorb an operational error, and nothing mutates.
func TestPairIdentityConflictStopsEveryConsumer(t *testing.T) {
	t.Run("admission", func(t *testing.T) {
		store, deps, current := newSupervisorProbeTestFixture(t)
		base := filepath.Dir(current.Binding().ConfigPath)
		writeConflictingLaunchWitness(t, store.Root, current.Binding())
		before := supervisorfixturepair.CapturePairFaultWitness(t, base)
		err := dispatchPairFault(t, "identity conflict", func(ctx context.Context) (*pueue.Client, error) {
			return supervisorprivateadmission.PreparePrivateAdmissionTransition(ctx, deps.supervisorLookup(), store, deps.SupervisorOptions)
		}, store.Root)
		if pairFaultReason(err) != "identity_conflict" {
			t.Fatalf("identity conflict was not reported: %v", err)
		}
		supervisorfixturepair.AssertPairFaultWitness(t, base, before)
	})
	t.Run("explicit migration", func(t *testing.T) {
		store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
		base := filepath.Dir(current.Binding().ConfigPath)
		writeConflictingLaunchWitness(t, store.Root, current.Binding())
		before := supervisorfixturepair.CapturePairFaultWitness(t, base)
		result := migratePairFault(t, "identity conflict", store.Root, deps, owner)
		if result.err == nil || result.response.SupervisorControl.ReasonCode != "identity_conflict" {
			t.Fatalf("explicit migration absorbed an identity conflict: %+v %v", result.response.SupervisorControl, result.err)
		}
		supervisorfixturepair.AssertPairFaultWitness(t, base, before)
	})
}

// A surviving private daemon must admit through the upgraded installed transport,
// not merely report owner_ready against a receipt for its removed installation.
func TestSupervisorUpgradeRemovedPairReachesFreshSubmission(t *testing.T) {
	for _, missing := range []string{"client", "daemon", "both"} {
		t.Run(missing, func(t *testing.T) { testSupervisorUpgradeRemovedPairSubmission(t, missing) })
	}
}

func testSupervisorUpgradeRemovedPairSubmission(t *testing.T, missing string) {
	t.Helper()
	f := newPublicContinuationFixture(t)
	f.deps = withSupervisorProbeRouting(t, f.deps, f.owner)
	f.deps.ResourceChecker = resourcecheck.Clear()
	f.deps.PublisherVersion = "upgrade-regression"
	const freshID = "ffffffffffffffffffffffffffffffff"
	// The finite CLI refuses enqueue unless the production commit has already
	// persisted this task's exact receipt. It records both operations once.
	script := strings.Replace(publicContinuationClient, `enqueue) [ "${4-}" != --help ] || printf '%s\n' 'Usage: pueue enqueue <TASK_IDS>...' ;;`, `enqueue) if [ "${4-}" = --help ]; then printf '%s\n' 'Usage: pueue enqueue <TASK_IDS>...'; else [ -f "$base/../tasks/`+freshID+`/supervisor.ref.json" ]; printf '%s\n' enqueue >> "$base/submissions"; fi ;;`, 1)
	execfixture.WriteExecutable(t, f.clientC, script)
	execfixture.WriteExecutable(t, f.clientD, script)
	legacy := f.client.Binding()
	legacy.ConfigDigest = taskdigest.ComputeSHA256([]byte("prior completed generation"))
	generationrecord.WriteHistory(t, f.store, legacy, f.client.Binding())
	before := generationrecord.Snapshot(t, f.owner.Root())
	historyPath := filepath.Join(f.owner.Root(), ".supervisor", "migration-history.json")
	before[historyPath] = testfile.Read(t, historyPath)
	selectedClient, selectedDaemon := f.clientC, f.daemonC
	if missing != "daemon" {
		if err := os.Remove(f.clientC); err != nil {
			t.Fatal(err)
		}
		selectedClient = f.clientD
	}
	if missing != "client" {
		if err := os.Remove(f.daemonC); err != nil {
			t.Fatal(err)
		}
		selectedDaemon = f.daemonD
	}
	brief := filepath.Join(f.owner.Base(), "fresh-brief.md")
	if err := os.WriteFile(brief, []byte("fresh upgrade admission"), 0o600); err != nil {
		t.Fatal(err)
	}
	result := runCommand(Arguments{Values: commandinput.Values{Command: "dispatch", Root: f.owner.Root(), TaskID: freshID, Provider: "fixture:test", Brief: brief, Cwd: filepath.Join(f.owner.Base(), "workspace"), Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}}}, f.deps)
	f.workErr = result.err
	if result.code != 0 || result.err != nil || result.response.Admission != task.AdmissionAdmitted.String() {
		t.Fatalf("removed installation did not reach fresh staged submission: code=%d response=%+v err=%v", result.code, result.response, result.err)
	}
	f.assertSuccessorBinding(t, result.response.TaskID)
	f.assertRuntimeScheduling(t, f.expectedRuntime(selectedClient, selectedDaemon))
	if got := testfile.Read(t, filepath.Join(f.owner.Root(), ".supervisor", "submissions")); string(got) != "add\nenqueue\n" {
		t.Fatalf("fresh admission did not commit before exactly one enqueue: %q", got)
	}
	generationrecord.RequireUnchanged(t, before)
	client, err := (supervisorcontrol.ControlRuntime{Options: f.deps.SupervisorOptions, Lookup: f.deps.supervisorLookup()}).PreparePrivateAdmission(t.Context(), f.store)
	probefixture.SettleSupervisorProbeTestClient(t, client, err)
	if err != nil || client == nil {
		t.Fatalf("authorized runtime did not stay passive: %v", err)
	}
	if err = client.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSupervisorUpgradeStatusReportsRuntimeSchedulingMiss(t *testing.T) {
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err := supervisorscheduling.EnsureAdmissionSchedulingContext(ctx, store.Root, current); err != nil {
		t.Fatal(err)
	}
	clientD, _ := writePublicContinuationPair(t, owner.Base(), "D")
	deps.InitialSupervisorExecutable = clientD
	for _, path := range []string{current.Binding().ClientExecutable, current.Binding().DaemonExecutable} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	before := testfile.Read(t, schedulingreceipt.Path(store.Root))
	result := supervisorStatus(store.Root, deps, supervisorview.New("status"))
	control := result.response.SupervisorControl
	if result.code != 1 || control.State != "unavailable" || control.ReasonCode != "scheduling_refresh_required" || control.NextAction != "run_supervisor_ensure_owner" {
		t.Fatalf("status hid runtime scheduling miss: code=%d control=%+v err=%v", result.code, control, result.err)
	}
	if after := testfile.Read(t, schedulingreceipt.Path(store.Root)); !bytes.Equal(before, after) {
		t.Fatal("status repaired runtime evidence")
	}
	if _, err := os.Stat(filepath.Join(store.Root, ".supervisor", "submissions")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("status submitted work: %v", err)
	}
}

func TestSupervisorStatusDoesNotMistakeEndpointForCompleteAdmission(t *testing.T) {
	store, deps, current, _ := newOwnedSupervisorProbeTestFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err := supervisorscheduling.EnsureAdmissionSchedulingContext(ctx, store.Root, current); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.Root, ".supervisor", "task-observation.lock")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	result := supervisorStatus(store.Root, deps, supervisorview.New("status"))
	control := result.response.SupervisorControl
	if result.code != 1 || control.State != "unavailable" || control.NextAction != "run_supervisor_ensure_owner" {
		t.Fatalf("reachable endpoint hid incomplete admission: code=%d control=%+v err=%v", result.code, control, result.err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("status repaired observation authority: %v", err)
	}
}

func TestSupervisorStatusKeepsConfigDriftMigrationGuidance(t *testing.T) {
	fixture := newHistoricalInstallationMigrationFixture(t, false)
	prepareClosedHistoricalStatusFixture(t, fixture)
	path := fixture.predecessor.ConfigPath
	before := testfile.Read(t, path)
	t.Cleanup(func() {
		if err := os.WriteFile(path, before, 0o600); err != nil {
			t.Error(err)
		}
	})
	if err := os.WriteFile(path, append(before, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	result := supervisorStatus(fixture.root, fixture.dependencies(), supervisorview.New("status"))
	control := result.response.SupervisorControl
	if result.code != 0 || result.err != nil || control.State != "legacy_present" || control.NextAction != "run_supervisor_migrate" {
		t.Fatalf("configuration drift lost migration guidance: code=%d control=%+v err=%v", result.code, control, result.err)
	}
}
