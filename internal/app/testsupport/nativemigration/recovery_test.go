package nativemigration

import (
	"context"
	"maps"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/nativecallbacks"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativemigration/internal/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativemigration/internal/termination"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativepair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/stoppedhistory"
	pueueenv "github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisormigration"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepair "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/pair"

	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationtarget"

	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// This component invokes the actual native migration callback before its wire
// projection. Preflight birth is represented only by its relevant effect: no
// initial Ensure runs after the real daemon is stopped. The fixture guard is
// not a production resident birth or managed-image eligibility proof.
func TestStoppedCurrentNativeMigrationWithCompletedUpgradeAndStaleInspectionHead(t *testing.T) {
	clientPath, daemonPath := nativepair.Require(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	probe := newStoppedMigrationNativeFixture(t)
	probe.bind(t, ctx, clientPath, daemonPath)
	owner, store, current, options := probe.owner, probe.store, probe.current, probe.options
	before, err := pueue.ObservePrivateExecutionTarget(ctx, store.Root, options)
	if err != nil || before.State() != pueue.ExecutionTargetRunning {
		t.Fatalf("current fixture daemon was not natively verified: state=%v err=%v", before.State(), err)
	}
	predecessor := stoppedhistory.Seed(t, ctx, store, current.Binding(), before)
	generationrecord.WriteGroup(t, store, predecessor)
	termination.Stop(t, ctx, owner, before)
	base := filepath.Dir(current.Binding().ConfigPath)
	witness := supervisorfixturepair.CapturePairFaultWitness(t, base)
	checkpoint := stoppedMigrationCheckpoint{legacy: predecessor, published: current.Binding(), history: string(testfile.Read(t, filepath.Join(base, "migration-history.json"))), starts: len(owner.DaemonWaits())}
	report, disposition, migrationErr := probe.migrate(t, ctx)
	if migrationErr != nil {
		failure.ErrorGraph(t, migrationErr)
		failure.Effects(t, store, base, witness, checkpoint.starts, owner)
		t.Fatalf("stopped current native migration callback failed before wire: report=%+v disposition=%+v", report, disposition)
	}
	if report.State != infrapreparation.ManualMigrationMigrated || disposition.Kind != infradisposition.DispositionStarted {
		t.Fatalf("native migration callback did not complete its ordinary restart: report=%+v disposition=%+v", report, disposition)
	}
	winner := checkpoint.verify(t, ctx, probe)
	if winner.PID() == before.PID() && winner.StartToken() == before.StartToken() {
		t.Fatal("stopped migration reused the predecessor native incarnation")
	}
	journal := stoppedhistory.InspectionRecords(t, store.Root)
	replayed, replayDisposition, replayErr := probe.migrate(t, ctx)
	if replayErr != nil || replayed.State != infrapreparation.ManualMigrationMigrated || replayDisposition.Kind != infradisposition.DispositionWarmReuse {
		t.Fatalf("healthy repeated migration failed: report=%+v disposition=%+v err=%v", replayed, replayDisposition, replayErr)
	}
	repeated := checkpoint.verify(t, ctx, probe)
	if repeated.PID() != winner.PID() || repeated.StartToken() != winner.StartToken() || !maps.Equal(journal, stoppedhistory.InspectionRecords(t, store.Root)) {
		t.Fatal("healthy repeated migration created another native generation or inspection edge")
	}
}

type stoppedMigrationInvocation struct {
	owner   *componentfixture.Owner
	store   *taskdir.Store
	current *pueue.Client
	options pueue.Options
	lookup  installation.ExecutableLookup
}

func (p stoppedMigrationInvocation) migrate(t *testing.T, ctx context.Context) (infrapreparation.ManualMigrationReport, infradisposition.Disposition, error) {
	t.Helper()
	selected := infralaunch.LaunchContext{Protocol: infraprotocol.RecordProtocolVersion, Root: p.store.Root, RootID: p.store.RootID, OS: runtime.GOOS, SupervisorExecutable: p.current.Binding().ClientExecutable, ControlEnvironment: pueueenv.Default(), MaintenanceEnvironment: []string{}}
	digest, err := selected.Digest()
	if err != nil {
		t.Fatal(err)
	}
	observation, err := infraobservation.NewPreparationObservation(p.owner, infralaunch.LaunchContextReference{SHA256: digest})
	if err != nil {
		t.Fatal(err)
	}
	options := p.options
	options.DaemonStartGuard = observation
	starts := len(p.owner.DaemonWaits())
	report, migrationErr := (supervisormigration.Migration{}).MigrateOwn(ctx, p.store, p.lookup, options, observation)
	p.owner.OwnClient(nil, migrationErr)
	p.owner.OwnDaemonClients(p.current, starts)
	return report, observation.Disposition(), migrationErr
}

type stoppedMigrationCheckpoint struct {
	legacy, published supervisorref.SupervisorRef
	history           string
	starts            int
}

func (c stoppedMigrationCheckpoint) verify(t *testing.T, ctx context.Context, p stoppedMigrationInvocation) pueue.ExecutionTarget {
	t.Helper()
	head, migrated, err := inspectiongroup.ReadGroupHead(ctx, p.store)
	if err != nil || !migrated || head.Supervisor != c.published {
		t.Fatalf("migration did not advance the exact inspection edge: migrated=%t head=%+v err=%v", migrated, head, err)
	}
	complete, err := inspectiongroup.GroupMigrationComplete(ctx, p.store, supervisorgeneration.InspectionGroup(p.store.RootID, c.legacy), supervisorgeneration.InspectionGroup(p.store.RootID, c.published))
	if err != nil || !complete {
		t.Fatalf("inspection edge is not canonically complete: complete=%t err=%v", complete, err)
	}
	if len(p.owner.DaemonWaits()) != c.starts+1 || string(testfile.Read(t, filepath.Join(p.store.Root, ".supervisor", "migration-history.json"))) != c.history {
		t.Fatal("ordinary recovery duplicated Start or changed completed private history")
	}
	published, found, err := bindingrecord.Read(p.store.Root)
	if err != nil || !found || published != c.published {
		t.Fatalf("ordinary migration changed its published private target: found=%t err=%v", found, err)
	}
	target, err := pueue.ObservePrivateExecutionTarget(ctx, p.store.Root, p.options)
	if err != nil || target.State() != pueue.ExecutionTargetRunning {
		t.Fatalf("migration did not verify the native daemon: state=%v err=%v", target.State(), err)
	}
	return target
}

// Store setup and cleanup registration intentionally use the test lifetime;
// native binding below retains the caller's finite operation context.
func newStoppedMigrationNativeFixture(t *testing.T) stoppedMigrationInvocation {
	t.Helper()
	owner := componentfixture.New(t, componentfixture.Persistent)
	store, err := taskdir.InitStore(owner.Root())
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	runner := applaunch.Executable(t)
	options := owner.SetupOptions(nativecallbacks.Default().ApplyTo(pueue.Options{ObservationTimeout: 10 * time.Second, ControlOwnerExecutable: runner, PrivateTerminalEventRunner: runner, Environment: pueueenv.Default()}))
	return stoppedMigrationInvocation{owner: owner, store: store, options: options}
}

func (p *stoppedMigrationInvocation) bind(t *testing.T, ctx context.Context, clientPath, daemonPath string) {
	t.Helper()
	p.options.RuntimeClientExecutable = clientPath
	current, err := p.owner.BindPrivate(ctx, clientPath, daemonPath, p.options)
	if err != nil {
		t.Fatal(err)
	}
	p.current = current
	p.lookup = installation.ExecutableLookup{InitialExecutable: clientPath, Environment: []string{}, AcceptedBootstrapPair: installation.BootstrapPair{Client: clientPath, Daemon: daemonPath}}
	err = pueue.WithExistingBootstrapLockContext(ctx, p.store.Root, func(locked context.Context) error {
		return supervisorscheduling.EnsureOrdinarySchedulingWithBootstrapLock(locked, p.store.Root, current)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNativeInspectionMigrationKeepsCompletedCanonicalPairOverUnacceptedProposal(t *testing.T) {
	clientPath, daemonPath := nativepair.Require(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	probe := newStoppedMigrationNativeFixture(t)
	probe.bind(t, ctx, clientPath, daemonPath)
	owner, store, current, options := probe.owner, probe.store, probe.current, probe.options
	running, err := pueue.ObservePrivateExecutionTarget(ctx, store.Root, options)
	if err != nil || running.State() != pueue.ExecutionTargetRunning {
		t.Fatalf("canonical current daemon unavailable: state=%v err=%v", running.State(), err)
	}
	legacy := stoppedhistory.Seed(t, ctx, store, current.Binding(), running)
	generationrecord.WriteGroup(t, store, legacy)
	proposalOwner := stoppedMigrationInvocation{owner: owner, store: store, current: current}
	proposalOwner.prepareOtherPair(t, ctx, legacy)
	lookup := installation.ExecutableLookup{InitialExecutable: clientPath, Environment: []string{}, AcceptedBootstrapPair: installation.BootstrapPair{Client: clientPath, Daemon: daemonPath}}
	var selected *pueue.Client
	err = pueue.WithBootstrapLockContext(ctx, store.Root, func(locked context.Context) error {
		head, _, prepareErr := inspectiongroup.ProveGroupHead(locked, store)
		if prepareErr != nil {
			return prepareErr
		}
		selected, prepareErr = migrationtarget.PrepareInspectionWithLock(locked, store, head, lookup, options)
		owner.OwnClient(selected, prepareErr)
		return prepareErr
	})
	if err != nil || selected == nil {
		t.Fatalf("app migration selector did not prepare canonical D: %v", err)
	}
	if selected.Binding() != current.Binding() {
		t.Fatalf("app migration selector replaced completed canonical D with unaccepted C': selected=%+v", selected.Binding())
	}
	history := string(testfile.Read(t, filepath.Join(store.Root, ".supervisor", "migration-history.json")))
	report, disposition, migrationErr := probe.migrate(t, ctx)
	if migrationErr != nil || report.State != infrapreparation.ManualMigrationMigrated || disposition.Kind != infradisposition.DispositionWarmReuse {
		t.Fatalf("outer app coordinator did not complete canonical D: report=%+v disposition=%+v err=%v", report, disposition, migrationErr)
	}
	head, migrated, readErr := inspectiongroup.ReadGroupHead(ctx, store)
	if readErr != nil || !migrated || head.Supervisor != current.Binding() || len(owner.DaemonWaits()) != 1 {
		t.Fatalf("outer app coordinator selected another edge/native generation: migrated=%t starts=%d err=%v", migrated, len(owner.DaemonWaits()), readErr)
	}
	if history != string(testfile.Read(t, filepath.Join(store.Root, ".supervisor", "migration-history.json"))) {
		t.Fatal("outer app inspection completion duplicated private migration")
	}
}

func (p stoppedMigrationInvocation) prepareOtherPair(t *testing.T, ctx context.Context, legacy supervisorref.SupervisorRef) {
	t.Helper()
	proposal := p.current.Binding()
	proposal.ClientExecutable = filepath.Join(p.owner.Base(), "unaccepted-pair", "pueue")
	proposal.DaemonExecutable = filepath.Join(filepath.Dir(proposal.ClientExecutable), "pueued")
	// Independent finite fixture programs supply another installed proposal;
	// no installed native executable is copied, read or hashed.
	supervisorfixtureexecutable.WriteExecutable(t, proposal.ClientExecutable, "#!/bin/sh\nprintf 'pueue 4.0.4\\n'\n")
	supervisorfixtureexecutable.WriteExecutable(t, proposal.DaemonExecutable, "#!/bin/sh\nexit 0\n")
	if !supervisorref.SameSupervisorIdentity(proposal, p.current.Binding()) || proposal == p.current.Binding() {
		t.Fatal("proposal does not exercise same-logical different-pair selection")
	}
	if err := inspectiongroup.PrepareGroupMigration(ctx, p.store, supervisorgeneration.InspectionGroup(p.store.RootID, legacy), supervisorgeneration.InspectionGroup(p.store.RootID, proposal)); err != nil {
		t.Fatal(err)
	}
}
