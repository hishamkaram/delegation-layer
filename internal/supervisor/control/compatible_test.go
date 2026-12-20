package control_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/schedulingrecord"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/installationfixture"
	supervisorroutefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/routefixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/schedulingreceipt"
	supervisorsetup "github.com/hishamkaram/delegation-layer/internal/supervisor/setup"
	supervisortaskcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol"
	taskpreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/preparation"
	fixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// These canonical store consumers use finite command fixtures. They establish
// passive generation/transport selection, not native daemon placement or exit.
func TestControlContinuationReadsCompatibleRuntimeWithoutInventory(t *testing.T) {
	for _, damaged := range []string{"client", "daemon", "both"} {
		t.Run(damaged, func(t *testing.T) {
			fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
			transport := compatibleControlTransport(t, fixture, damaged)
			before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
			client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: installation.ExecutableLookup{InitialExecutable: transport.ClientExecutable}}).PrepareContinuation(t.Context(), fixture.Store, source)
			requireCompatibleControlClient(t, client, err, fixture.Target, transport)
			if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
				t.Fatal("passive continuation changed durable state or staged inventory")
			}
		})
	}
}

func TestControlRuntimeSavedCapturedPATHRefusalDoesNotRouteOwner(t *testing.T) {
	fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	removeCompatibleControlExecutable(t, fixture.Target.ClientExecutable)
	removeCompatibleControlExecutable(t, fixture.Legacy.ClientExecutable)
	available := fixturepaths.CanonicalTempDir(t)
	fixtureexecutable.WriteExecutable(t, filepath.Join(available, "pueue"), controlfixture.ParentMigrationClient)
	fixtureexecutable.WriteExecutable(t, filepath.Join(available, "pueued"), "#!/bin/sh\nexit 0\n")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(cwd, available)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	routing := controlfixture.SelectedControlRouting{Saved: func(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		calls++
		return infradisposition.Disposition{}, errors.New("owner must not receive a refused lookup")
	}}
	lookup := installation.ExecutableLookup{Environment: []string{"PATH=" + relative}}
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: lookup, Routing: routing}).RecoverSaved(t.Context(), fixture.Store, fixture.Legacy, source)
	if client != nil {
		t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("refused lookup returned a client")))
	}
	if !errors.Is(err, exec.ErrDot) || calls != 0 {
		t.Fatalf("lookup refusal softened into owner recovery: calls=%d err=%v", calls, err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("refused lookup changed durable state")
	}
}

func TestPrepareAdmissionSupervisorAcceptsCompatibleDaemonBeforeScheduling(t *testing.T) {
	fixture, _ := supervisorroutefixture.NewWarmContinuationFixture(t)
	source := supervisorroutefixture.RoutedMetadataSourceForTask(t, fixture, fixture.Target, strings.Repeat("b", 32))
	transport := compatibleControlTransport(t, fixture, "client")
	runtimeBinding := fixture.Target
	runtimeBinding.ClientExecutable, runtimeBinding.DaemonExecutable = transport.ClientExecutable, transport.DaemonExecutable
	controlfixture.WriteContinuationFixtureRecord(t, filepath.Join(fixture.Store.Root, ".supervisor", "ordinary-scheduling.json"), schedulingreceipt.Record{
		SchemaVersion: task.SchemaVersion, Revision: schedulingreceipt.Revision, Supervisor: runtimeBinding,
		StagedLaunch: pueue.StagedLaunchCapability{AddStashed: true, EnqueueByID: true},
	})
	selection := supervisorconfig.AdmissionSelection{SavedSupervisor: &fixture.Target, ContinuationSource: source}
	runtime := supervisorconfig.AdmissionOptions{Control: fixture.Options, InitialExecutable: transport.ClientExecutable}
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := supervisorsetup.PrepareAdmissionSupervisorContext(t.Context(), selection, runtime, fixture.Store, false, "", true)
	requireCompatibleControlClient(t, client, err, fixture.Target, runtimeBinding)
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("compatible transport changed canonical generation, scheduling receipt, task records or queue-repair state")
	}
}

func TestPrivateAdmissionRuntimeRefusesDifferentLogicalGenerationWithoutAuthorization(t *testing.T) {
	fixture, _ := supervisorroutefixture.NewWarmContinuationFixture(t)
	selected := fixture.Target
	selected.ConfigDigest = taskdigest.ComputeSHA256([]byte("different bound configuration"))
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	err := pueue.CheckPrivateAdmissionRuntime(t.Context(), fixture.Store.Root, selected)
	if !errors.Is(err, pueue.ErrPrivateSupervisorSubmissionIncomplete) {
		t.Fatalf("different logical generation gained admission: %v", err)
	}
	if _, present, readErr := schedulingrecord.Read(fixture.Store.Root); readErr != nil || present {
		t.Fatalf("refused generation published scheduling authority: present=%t err=%v", present, readErr)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("early generation refusal changed canonical records or queue-repair state")
	}
}

func TestPrepareTaskSupervisorDefersCompatibleRuntimeMaintenance(t *testing.T) {
	fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	transport := compatibleControlTransport(t, fixture, "client")
	td, err := fixture.Store.OpenTask(source.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	_, meta, readErr := td.PreparedRecords()
	if err = errors.Join(readErr, td.Close()); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(fixturepaths.CanonicalTempDir(t), "delegate-run")
	fixtureexecutable.WriteExecutable(t, runner, "new managed runner fixture")
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := taskpreparation.PrepareTaskSupervisorWithRouting(t.Context(), fixture.Store, fixture.Legacy, meta, supervisortaskcontrol.TaskSupervisorObservationOptions{
		Control: fixture.Options, Lookup: installation.ExecutableLookup{InitialExecutable: transport.ClientExecutable}, RunnerExecutable: runner, Source: source,
	})
	if client != nil {
		defer func() {
			if closeErr := client.CloseAfterPending(err); closeErr != nil {
				t.Error(closeErr)
			}
		}()
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("compatible observation installed a runner or published a maintenance receipt")
	}
	if err != nil || client != nil {
		t.Fatalf("compatible observation did not defer automatic maintenance: client=%v err=%v", client != nil, err)
	}
}

func TestControlRuntimeSavedUnavailablePairStillRoutesOwner(t *testing.T) {
	fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	removeCompatibleControlExecutable(t, fixture.Target.ClientExecutable)
	removeCompatibleControlExecutable(t, fixture.Legacy.ClientExecutable)
	want := errors.New("owner route result")
	calls := 0
	routing := controlfixture.SelectedControlRouting{Saved: func(_ context.Context, store *taskdir.Store, _ infralaunch.LaunchContext, observed infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		calls++
		if store != fixture.Store || observed != source {
			t.Fatal("unavailable transport changed owner routing target")
		}
		return infradisposition.Disposition{}, want
	}}
	transport := capturedPATHControlPair(t, fixture.Target)
	lookup := installation.ExecutableLookup{InitialExecutable: transport.ClientExecutable}
	fixture.Options.Environment = append(fixture.Options.Environment, "CONTROL_FIXTURE_UNAVAILABLE=1")
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: lookup, Routing: routing}).RecoverSaved(t.Context(), fixture.Store, fixture.Legacy, source)
	if client != nil {
		t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("failed owner contact returned a client")))
	}
	if !errors.Is(err, want) || calls != 1 {
		t.Fatalf("unavailable pair blocked or repeated owner route: calls=%d err=%v", calls, err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("unavailable pair performed local preparation")
	}
}

func TestControlRuntimeSavedEmptyCapturedPATHRefusesOwnerRoute(t *testing.T) {
	fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	removeCompatibleControlExecutable(t, fixture.Target.ClientExecutable)
	removeCompatibleControlExecutable(t, fixture.Legacy.ClientExecutable)
	ambient := capturedPATHControlPair(t, fixture.Target)
	t.Setenv("PATH", filepath.Dir(ambient.ClientExecutable))
	lookup := installation.ExecutableLookup{Environment: []string{"PATH=" + fixturepaths.CanonicalTempDir(t)}}
	want := exec.ErrNotFound
	calls := 0
	routing := controlfixture.SelectedControlRouting{Saved: func(_ context.Context, store *taskdir.Store, _ infralaunch.LaunchContext, observed infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		calls++
		if store != fixture.Store || observed != source {
			t.Fatal("captured PATH absence changed the owner subject")
		}
		return infradisposition.Disposition{}, want
	}}
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: lookup, Routing: routing}).RecoverSaved(t.Context(), fixture.Store, fixture.Legacy, source)
	if client != nil {
		t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("empty captured PATH used an ambient client")))
	}
	if !errors.Is(err, want) || calls != 0 {
		t.Fatalf("captured PATH absence reached owner contact or ambient fallback: calls=%d err=%v", calls, err)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("captured PATH absence performed local preparation")
	}
}

func TestControlRuntimeSavedReadsCapturedPATHTransport(t *testing.T) {
	fixture, _ := supervisorroutefixture.NewWarmContinuationFixture(t)
	source := supervisorroutefixture.RoutedMetadataSourceForTask(t, fixture, fixture.Target, strings.Repeat("b", 32))
	transport := capturedPATHControlPair(t, fixture.Target)
	for _, path := range []string{fixture.Target.ClientExecutable, fixture.Target.DaemonExecutable} {
		removeCompatibleControlExecutable(t, path)
	}
	t.Setenv("PATH", fixturepaths.CanonicalTempDir(t))
	lookup := installation.ExecutableLookup{Environment: []string{"PATH=" + filepath.Dir(transport.ClientExecutable)}}
	calls := 0
	routing := controlfixture.SelectedControlRouting{Saved: func(context.Context, *taskdir.Store, infralaunch.LaunchContext, infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
		calls++
		return infradisposition.Disposition{}, errors.New("live captured PATH transport must not route preparation")
	}}
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: lookup, Routing: routing}).RecoverSaved(t.Context(), fixture.Store, fixture.Target, source)
	requireCompatibleControlClient(t, client, err, fixture.Target, transport)
	if calls != 0 {
		t.Fatalf("live captured PATH transport contacted owner %d times", calls)
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("captured PATH transport changed durable state or staged inventory")
	}
}

func capturedPATHControlPair(t *testing.T, saved supervisorref.SupervisorRef) supervisorref.SupervisorRef {
	t.Helper()
	directory := fixturepaths.CanonicalTempDir(t)
	client, daemon := controlfixture.ParentMigrationClient+"\n# captured PATH transport\n", "#!/bin/sh\nexit 0\n# captured PATH daemon\n"
	saved.ClientExecutable, saved.DaemonExecutable = filepath.Join(directory, "pueue"), filepath.Join(directory, "pueued")
	saved.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	saved.ClientSHA256, saved.DaemonSHA256 = "", ""
	fixtureexecutable.WriteExecutable(t, saved.ClientExecutable, client)
	fixtureexecutable.WriteExecutable(t, saved.DaemonExecutable, daemon)
	return saved
}

func TestControlRuntimeSavedReadsCompatibleRuntimeWithoutInventory(t *testing.T) {
	fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	transport := compatibleControlTransport(t, fixture, "client")
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: installation.ExecutableLookup{InitialExecutable: transport.ClientExecutable}}).RecoverSaved(t.Context(), fixture.Store, fixture.Legacy, source)
	// Ordinary saved recovery preserves MAIN's original saved-A candidate.
	// Its runtime config is active C; continuation instead supplies derived C.
	want := fixture.Target
	want.ClientExecutable, want.ClientSHA256 = fixture.Legacy.ClientExecutable, fixture.Legacy.ClientSHA256
	want.DaemonExecutable, want.DaemonSHA256 = fixture.Legacy.DaemonExecutable, fixture.Legacy.DaemonSHA256
	requireCompatibleControlClient(t, client, err, fixture.Legacy, want)
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("passive saved recovery changed durable state or staged inventory")
	}
}

func TestControlContinuationPreservesLegacyClientUpdateAndUnusedInventoryFault(t *testing.T) {
	fixture := controlfixture.NewSavedControlFixture(t)
	fixture.Target = controlfixture.LegacyRawControlPair(t, fixture)
	fixture.Legacy = fixture.Target
	base := filepath.Join(fixture.Store.Root, ".supervisor")
	for _, directory := range []string{"data", "run"} {
		if err := os.MkdirAll(filepath.Join(base, directory), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	installationfixture.WriteHistoricalSupervisorBinding(t, fixture.Store.Root, fixture.Target)
	controlfixture.WriteContinuationFixtureRecord(t, filepath.Join(base, "daemon.identity.json"), controlfixture.ParentMigrationIdentity(fixture.Target))
	source := supervisorroutefixture.RoutedMetadataSource(t, fixture, fixture.Target)
	changed := []byte(controlfixture.ParentMigrationClient + "\n# supported updated legacy client\n")
	if err := os.WriteFile(fixture.Target.ClientExecutable, changed, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "pueue-pair.json"), []byte("invalid unused inventory"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := fixture.Target
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: installation.ExecutableLookup{InitialExecutable: "/unavailable-installation/pueue"}}).PrepareContinuation(t.Context(), fixture.Store, source)
	requireCompatibleControlClient(t, client, err, fixture.Target, want)
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("legacy client update changed durable state during observation")
	}
}

func TestControlContinuationRefusesDamagedManagedPair(t *testing.T) {
	fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	transport := compatibleControlTransport(t, fixture, "nonverifying")
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: installation.ExecutableLookup{InitialExecutable: transport.ClientExecutable}}).PrepareContinuation(t.Context(), fixture.Store, source)
	if client != nil {
		t.Fatal(privateadmission.ClosePrivateAdmissionTransition(client, errors.New("damaged managed pair returned a client")))
	}
	if err == nil {
		t.Fatal("managed integrity fault was ignored in favor of another installation")
	}
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("managed integrity refusal changed durable state")
	}
}

func TestControlContinuationHealthyPairIgnoresUnavailableTransport(t *testing.T) {
	fixture, source := supervisorroutefixture.NewWarmContinuationFixture(t)
	lookup := installation.ExecutableLookup{InitialExecutable: filepath.Join(fixture.Store.Root, "unavailable-installation", "pueue")}
	before := controlfixture.ParentMigrationTree(t, fixture.Store.Root)
	client, err := (supervisorcontrol.ControlRuntime{Options: fixture.Options, Lookup: lookup}).PrepareContinuation(t.Context(), fixture.Store, source)
	requireCompatibleControlClient(t, client, err, fixture.Target, fixture.Target)
	if !maps.Equal(before, controlfixture.ParentMigrationTree(t, fixture.Store.Root)) {
		t.Fatal("healthy continuation changed durable state")
	}
}

func compatibleControlTransport(t *testing.T, fixture controlfixture.ParentMigrationFixture, damaged string) supervisorref.SupervisorRef {
	t.Helper()
	transport := controlfixture.ParentMigrationPair(t, fixture, "compatible-transport")
	// Model a supported legacy publication without an inventory pointer. The
	// available installation remains explicit; PATH cannot supply its pair.
	switch damaged {
	case "client":
		removeCompatibleControlExecutable(t, fixture.Target.ClientExecutable)
	case "daemon":
		removeCompatibleControlExecutable(t, fixture.Target.DaemonExecutable)
	case "both":
		removeCompatibleControlExecutable(t, fixture.Target.ClientExecutable)
		removeCompatibleControlExecutable(t, fixture.Target.DaemonExecutable)
	case "nonverifying":
		if err := os.WriteFile(fixture.Target.ClientExecutable, []byte("changed owned fixture bytes"), 0o700); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown fixture damage %q", damaged)
	}
	return transport
}

func removeCompatibleControlExecutable(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func requireCompatibleControlClient(t *testing.T, client *pueue.Client, err error, saved, runtime supervisorref.SupervisorRef) {
	t.Helper()
	// The fixture's expected paths/config remain independent; runtime transport
	// always uses the installed-path representation, never historical byte SHAs.
	runtime.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	runtime.ClientSHA256, runtime.DaemonSHA256 = "", ""
	if client != nil {
		defer func() {
			if closeErr := client.CloseAfterPending(err); closeErr != nil {
				t.Error(closeErr)
			}
		}()
	}
	if err != nil || client == nil {
		t.Fatalf("passive compatible control required preparation: %v", err)
	}
	if client.Binding() != saved || client.RuntimeBinding() != runtime {
		t.Fatalf("control identity changed: saved=%+v runtime=%+v", client.Binding(), client.RuntimeBinding())
	}
	if _, err = client.Snapshot(t.Context()); err != nil {
		t.Fatal(fmt.Errorf("compatible client cannot observe status: %w", err))
	}
}
