package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicaltask"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectiontasks"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordsnapshot"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	supervisorretry "github.com/hishamkaram/delegation-layer/internal/supervisor/retry"
	supervisorrunnerrepair "github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	supervisorsetup "github.com/hishamkaram/delegation-layer/internal/supervisor/setup"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentrouting"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	probelog "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/commandlog"
	probeprogram "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/program"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/stalereceipt"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestPreparePrivateAdmissionSupervisorRecoversPendingPublication(t *testing.T) {
	store, deps, original, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	base := filepath.Dir(original.Binding().ConfigPath)
	identityPath := filepath.Join(base, "supervisor.identity.json")
	pendingPath := filepath.Join(base, "identity.pending.json")
	identityBefore := testfile.Read(t, identityPath)
	daemonPath := filepath.Join(base, "daemon.identity.json")
	daemonBefore := testfile.Read(t, daemonPath)
	startLog := filepath.Join(base, "daemon-started")
	testfile.Require(t, startLog, []byte("started\n"))
	assertSupervisorProbeTestNoAdmissionAuthority(t, store)
	successor, pendingData := generationrecord.Stage(t, original.Binding(), deps.SupervisorOptions, identityBefore)

	probeContext, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	probed, err := supervisorprivateadmission.ProbePrivateAdmissionSupervisor(probeContext, store, successor.ClientExecutable, successor.DaemonExecutable, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, probed, err)
	if err != nil || probed != nil {
		t.Fatalf("app probe did not defer the pending publication to recovery: client=%v err=%v", probed, err)
	}
	testfile.Require(t, identityPath, identityBefore)
	testfile.Require(t, pendingPath, pendingData)
	testfile.Require(t, daemonPath, daemonBefore)
	testfile.Require(t, startLog, []byte("started\n"))

	// Exercise the application admission entrypoint. It must choose its own
	// exclusive fallback; the test does not call PreparePrivateWithLock.
	recovered, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, recovered, err)
	if err != nil || recovered == nil {
		t.Fatalf("app admission did not recover the pending publication: client=%v err=%v", recovered, err)
	}
	if got := recovered.Binding(); got != successor {
		t.Fatalf("admission returned the wrong recorded successor: got=%+v want=%+v", got, successor)
	}
	published := generationrecord.DecodePublication(t, testfile.Read(t, identityPath))
	var binding supervisorref.SupervisorRef
	if decodeErr := controlrecord.DecodeStrict(published["binding"], &binding); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if binding != successor {
		t.Fatalf("admission did not publish the recorded successor: got=%+v want=%+v", binding, successor)
	}
	if _, statErr := os.Stat(pendingPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("pending publication survived admission recovery: %v", statErr)
	}
	if complete, migrationErr := generationhistory.Complete(store.Root, successor); migrationErr != nil || !complete {
		t.Fatalf("recovered generation is still incomplete: complete=%t err=%v", complete, migrationErr)
	}
	generationrecord.RequireDaemon(t, daemonPath, successor)
	testfile.Require(t, startLog, []byte("started\n"))
	assertSupervisorProbeTestNoAdmissionAuthority(t, store)
}

func TestPreparePrivateAdmissionSupervisorElectsOneColdPolicyTransition(t *testing.T) {
	store, deps, original, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	base := filepath.Dir(original.Binding().ConfigPath)
	parallelLog := filepath.Join(base, "parallel")
	probelog.ClearStatus(t, base)
	probelog.ClearGroup(t, base)
	const callers = 24
	for _, client := range prepareSupervisorProbeAdmissions(t, store, deps, callers) {
		if client == nil {
			t.Fatal("concurrent private admission returned a nil supervisor")
		}
		if closeErr := client.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	probelog.RequireNoStatus(t, base)
	probelog.RequireGroups(t, base, 3)
	parallel, err := os.ReadFile(parallelLog)
	if err != nil {
		t.Fatalf("read scheduling command log: %v", err)
	}
	if count := bytes.Count(parallel, []byte("parallel\n")); count != 1 {
		t.Fatalf("parallel policy command count = %d, want 1; log=%q", count, parallel)
	}
	probelog.RequireStarts(t, base, 1)
	snapshot, err := original.Snapshot(t.Context())
	if err != nil {
		t.Fatalf("observe configured private scheduling: %v", err)
	}
	configured, err := supervisorscheduling.OrdinarySchedulingConfiguredGroups(store.Root, original.Binding(), snapshot.Groups)
	if err != nil || !configured {
		t.Fatalf("ordinary scheduling receipt was not published: configured=%t err=%v", configured, err)
	}

	// A warm root only observes its already-published scheduling policy. It
	// must not reconfigure Pueue or launch another daemon.
	warm, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, warm, err)
	if err != nil {
		t.Fatalf("warm private admission failed: %v", err)
	}
	parallel, err = os.ReadFile(parallelLog)
	if err != nil {
		t.Fatal(err)
	}
	if count := bytes.Count(parallel, []byte("parallel\n")); count != 1 {
		t.Fatalf("warm private admission reconfigured ordinary scheduling: count=%d log=%q", count, parallel)
	}
	probelog.RequireGroups(t, base, 3)
	probelog.RequireStarts(t, base, 1)
}

func TestPreparePrivateAdmissionSupervisorWarmConcurrencyUsesNoControlCommands(t *testing.T) {
	store, deps, _, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	initial, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, initial, err)
	if err != nil || initial == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", initial, err)
	}
	if closeErr := initial.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	base := filepath.Dir(initial.Binding().ConfigPath)
	probelog.ClearStatus(t, base)
	probelog.ClearGroup(t, base)

	const callers = 64
	for _, client := range prepareSupervisorProbeAdmissions(t, store, deps, callers) {
		if client == nil {
			t.Fatal("concurrent warm admission returned a nil supervisor")
		}
		if closeErr := client.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	probelog.RequireNoStatus(t, base)
	probelog.RequireGroups(t, base, 0)
	probelog.RequireStarts(t, base, 1)
}

func TestPreparePrivateAdmissionSupervisorRepairsMissingTaskObservationLock(t *testing.T) {
	store, deps, original, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	base := filepath.Dir(original.Binding().ConfigPath)
	if err := os.Remove(filepath.Join(base, "task-observation.lock")); err != nil {
		t.Fatal(err)
	}
	if ready, err := pueue.PrivateTaskObservationReady(store.Root); err != nil || ready {
		t.Fatalf("missing task observation lock reported ready: ready=%t err=%v", ready, err)
	}
	probelog.ClearStatus(t, base)
	probelog.ClearGroup(t, base)

	repaired, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, repaired, err)
	if err != nil || repaired == nil {
		t.Fatalf("admission did not repair task observation coordination: client=%v err=%v", repaired, err)
	}
	if ready, readyErr := pueue.PrivateTaskObservationReady(store.Root); readyErr != nil || !ready {
		t.Fatalf("task observation coordination remains unavailable: ready=%t err=%v", ready, readyErr)
	}
	probelog.RequireNoStatus(t, base)
	probelog.RequireStarts(t, base, 1)
}

func TestPreparePrivateAdmissionSupervisorRepairsStaleSchedulingWithoutQueueScan(t *testing.T) {
	store, deps, original, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	base := filepath.Dir(original.Binding().ConfigPath)
	parallelLog := filepath.Join(base, "parallel")
	probelog.ClearStatus(t, base)
	probelog.ClearGroup(t, base)

	initial, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
	probefixture.SettleSupervisorProbeTestClient(t, initial, err)
	if err != nil || initial == nil {
		t.Fatalf("initial private admission failed: client=%v err=%v", initial, err)
	}
	if closeErr := initial.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	stalereceipt.Replace(t, store.Root)
	if recorded, receiptErr := supervisorscheduling.OrdinarySchedulingRecorded(store.Root, original.Binding()); receiptErr != nil || recorded {
		t.Fatalf("stale scheduling receipt = %t, %v; want false, nil", recorded, receiptErr)
	}
	err = os.WriteFile(filepath.Join(base, "reject-status"), nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	const callers = 64
	for _, client := range prepareSupervisorProbeAdmissions(t, store, deps, callers) {
		if client == nil {
			t.Fatal("concurrent stale-scheduling repair returned a nil supervisor")
		}
		if closeErr := client.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	probelog.RequireNoStatus(t, base)
	probelog.RequireGroups(t, base, 6)
	parallel, err := os.ReadFile(parallelLog)
	if err != nil {
		t.Fatalf("read stale-scheduling command log: %v", err)
	}
	if count := bytes.Count(parallel, []byte("parallel\n")); count != 2 {
		t.Fatalf("stale scheduling policy command count = %d, want 2; log=%q", count, parallel)
	}
	probelog.RequireStarts(t, base, 1)
}

func prepareSupervisorProbeAdmissions(t *testing.T, store *taskdir.Store, deps Dependencies, callers int) []*pueue.Client {
	t.Helper()
	start := make(chan struct{})
	errs := make(chan error, callers)
	clients := make(chan *pueue.Client, callers)
	var calls sync.WaitGroup
	for range callers {
		calls.Add(1)
		go func() {
			defer calls.Done()
			<-start
			client, err := preparePrivateAdmissionSupervisor(deps, store, deps.SupervisorOptions)
			if err == nil {
				clients <- client
			}
			errs <- err
		}()
	}
	close(start)
	calls.Wait()
	close(errs)
	close(clients)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent private admission failed: %v", err)
		}
	}
	result := make([]*pueue.Client, 0, callers)
	for client := range clients {
		result = append(result, client)
	}
	return result
}

func TestPrepareAdmissionSupervisorConfiguresContinuationScheduling(t *testing.T) {
	store, deps, original := newSupervisorProbeTestFixture(t)
	base := filepath.Dir(original.Binding().ConfigPath)
	parallelLog := filepath.Join(base, "parallel")
	saved := original.Binding()

	continuation, err := supervisorsetup.PrepareAdmissionSupervisorContext(t.Context(), supervisorAdmissionSelection(Arguments{savedSupervisor: &saved}, deps.withCapturedEnvironment()), supervisorAdmissionOptions(deps, deps.SupervisorOptions), store, false, "", true)
	probefixture.SettleSupervisorProbeTestClient(t, continuation, err)
	if err != nil || continuation == nil {
		t.Fatalf("continuation admission did not configure private scheduling: client=%v err=%v", continuation, err)
	}
	parallel, err := os.ReadFile(parallelLog)
	if err != nil {
		t.Fatalf("read continuation scheduling log: %v", err)
	}
	if count := bytes.Count(parallel, []byte("parallel\n")); count != 1 {
		t.Fatalf("continuation policy command count = %d, want 1; log=%q", count, parallel)
	}
	snapshot, err := continuation.Snapshot(t.Context())
	if err != nil {
		t.Fatalf("observe continuation supervisor: %v", err)
	}
	configured, err := supervisorscheduling.OrdinarySchedulingConfiguredGroups(store.Root, continuation.RuntimeBinding(), snapshot.Groups)
	if err != nil || !configured {
		t.Fatalf("continuation did not publish ordinary scheduling receipt: configured=%t err=%v", configured, err)
	}

	warm, err := supervisorsetup.PrepareAdmissionSupervisorContext(t.Context(), supervisorAdmissionSelection(Arguments{savedSupervisor: &saved}, deps.withCapturedEnvironment()), supervisorAdmissionOptions(deps, deps.SupervisorOptions), store, false, "", true)
	probefixture.SettleSupervisorProbeTestClient(t, warm, err)
	if err != nil || warm == nil {
		t.Fatalf("warm continuation admission failed: client=%v err=%v", warm, err)
	}
	parallel, err = os.ReadFile(parallelLog)
	if err != nil {
		t.Fatal(err)
	}
	if count := bytes.Count(parallel, []byte("parallel\n")); count != 1 {
		t.Fatalf("warm continuation reconfigured scheduling: count=%d log=%q", count, parallel)
	}
}

func TestEnsurePrivateQueuedRunnerRepairElectsOneQueueScan(t *testing.T) {
	store, _, supervisor := newSupervisorProbeTestFixture(t)
	base := filepath.Dir(supervisor.Binding().ConfigPath)
	statusLog := filepath.Join(base, "status")
	if err := os.WriteFile(statusLog, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, runner, "runner")

	const callers = 24
	start := make(chan struct{})
	errs := make(chan error, callers)
	var calls sync.WaitGroup
	for range callers {
		calls.Add(1)
		go func() {
			defer calls.Done()
			<-start
			errs <- supervisorrunnerrepair.EnsurePrivateQueuedRunnerRepair(store, supervisor, runner)
		}()
	}
	close(start)
	calls.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent runner repair failed: %v", err)
		}
	}
	status, err := os.ReadFile(statusLog)
	if err != nil {
		t.Fatal(err)
	}
	if count := bytes.Count(status, []byte("status\n")); count != 1 {
		t.Fatalf("queue repair status scan count = %d, want 1; log=%q", count, status)
	}
	if err = supervisorrunnerrepair.EnsurePrivateQueuedRunnerRepair(store, supervisor, runner); err != nil {
		t.Fatalf("warm runner repair failed: %v", err)
	}
	status, err = os.ReadFile(statusLog)
	if err != nil {
		t.Fatal(err)
	}
	if count := bytes.Count(status, []byte("status\n")); count != 1 {
		t.Fatalf("warm runner repair repeated queue scan: count=%d log=%q", count, status)
	}
}

func TestRepairPrivateQueueForTaskElectsOneQueueScanAcrossCallers(t *testing.T) {
	store, deps, supervisor, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	if err := supervisorscheduling.EnsureAdmissionScheduling(store, supervisor, deps.SupervisorOptions); err != nil {
		t.Fatal(err)
	}
	base := filepath.Dir(supervisor.Binding().ConfigPath)
	statusLog := filepath.Join(base, "status")
	if err := os.WriteFile(statusLog, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, runner, "runner")
	brief := []byte("queue repair source")
	request := historicaltask.Record(store.RootID, supervisorfixturepaths.CanonicalTempDir(t), brief)
	profile := fixtureturn.ExecutionProfile(&request, runner, nil)
	meta := tasktaskmeta.NewMeta(request, profile, supervisor.Binding(), runner, metarecord.RunnerOwnershipManaged, "queue-repair-test")
	td, err := store.CreateTask(request.TaskID, &request, brief, &meta)
	owner.OwnTask(td)
	if err != nil {
		t.Fatal(err)
	}
	deps.RunnerExecutable = runner
	options := supervisorAdmissionOptions(deps, deps.SupervisorOptions)

	const callers = 24
	start := make(chan struct{})
	errs := make(chan error, callers)
	var calls sync.WaitGroup
	for range callers {
		calls.Add(1)
		go func() {
			defer calls.Done()
			<-start
			errs <- supervisorretry.RepairQueueForTask(t.Context(), store, supervisor.Binding(), &meta, options)
		}()
	}
	close(start)
	calls.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent task runner repair failed: %v", err)
		}
	}
	status, err := os.ReadFile(statusLog)
	if err != nil {
		t.Fatal(err)
	}
	if count := bytes.Count(status, []byte("status\n")); count != 1 {
		t.Fatalf("task runner repair status scan count = %d, want 1; log=%q", count, status)
	}
}

func TestRepairPrivateQueueForTaskRefusesUnconnectedWarmBindingBeforeMaintenance(t *testing.T) {
	store, deps, supervisor, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	if err := supervisorscheduling.EnsureAdmissionScheduling(store, supervisor, deps.SupervisorOptions); err != nil {
		t.Fatal(err)
	}
	warm, err := supervisorprivateadmission.ProbePrivateAdmissionSupervisor(t.Context(), store, "", "", deps.SupervisorOptions)
	owner.OwnClient(warm, err)
	if closeErr := supervisorprivateadmission.ClosePrivateAdmissionTransition(warm, err); closeErr != nil || warm == nil {
		t.Fatalf("fixture is not a ready admission generation: client=%v err=%v", warm != nil, closeErr)
	}
	runner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, runner, "runner")
	brief := []byte("unconnected queue repair source")
	request := historicaltask.Record(store.RootID, supervisorfixturepaths.CanonicalTempDir(t), brief)
	profile := fixtureturn.ExecutionProfile(&request, runner, nil)
	saved := supervisor.Binding()
	saved.ConfigDigest = taskdigest.ComputeSHA256([]byte("unconnected historical configuration"))
	meta := tasktaskmeta.NewMeta(request, profile, saved, runner, metarecord.RunnerOwnershipManaged, "queue-repair-test")
	td, err := store.CreateTask(request.TaskID, &request, brief, &meta)
	owner.OwnTask(td)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Dir(supervisor.Binding().ConfigPath)
	probelog.ClearCommands(t, base)
	socketPath := strings.TrimPrefix(supervisor.Binding().Endpoint, "unix:")
	socket, err := os.Lstat(socketPath)
	if err != nil || socket.Mode()&os.ModeSocket == 0 {
		t.Fatalf("fixture endpoint is not a socket: info=%v err=%v", socket, err)
	}
	before := recordsnapshot.Read(t, store.Root)
	deps.RunnerExecutable = runner
	deps.SupervisorOptions.Observer = func(event queueprotocol.CommandEvent) {
		if event.Stage == "entry" {
			t.Error("unconnected warm binding launched a supervisor command before refusal")
		}
	}
	err = supervisorretry.RepairQueueForTask(t.Context(), store, meta.SupervisorConfig, &meta, supervisorAdmissionOptions(deps, deps.SupervisorOptions))
	if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) || !errors.Is(err, queueprotocol.ErrBinding) {
		t.Errorf("unconnected warm binding did not require migration: %v", err)
	}
	probelog.RequireNoCommands(t, base)
	probelog.RequireStarts(t, base, 1)
	if _, err = os.Lstat(filepath.Join(store.Root, "runner-repair")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unconnected warm binding published runner repair state: %v", err)
	}
	recordsnapshot.RequireUnchanged(t, "unconnected warm binding", store.Root, before)
	after, err := os.Lstat(socketPath)
	if err != nil || !os.SameFile(socket, after) || socket.Mode() != after.Mode() || !socket.ModTime().Equal(after.ModTime()) {
		t.Fatalf("unconnected warm binding changed its socket: before=%v after=%v err=%v", socket, after, err)
	}
}

func newSupervisorProbeTestFixture(t *testing.T) (*taskdir.Store, Dependencies, *pueue.Client) {
	t.Helper()
	store, deps, client, _ := newOwnedSupervisorProbeTestFixture(t)
	return store, deps, client
}

// Direct preparation fixtures receive their actual owner separately. Public
// command dependencies remain free of lifecycle grants and implicit routing.
func newOwnedSupervisorProbeTestFixture(t *testing.T) (*taskdir.Store, Dependencies, *pueue.Client, *componentfixture.Owner) {
	t.Helper()
	store, deps, owner := newColdSupervisorProbeTestFixture(t)
	// Preserve the owned namespace in failure output before the first Start.
	t.Logf("supervisor probe fixture root=%s", store.Root)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	client, err := owner.BindPrivate(ctx, deps.InitialSupervisorExecutable, filepath.Join(filepath.Dir(deps.InitialSupervisorExecutable), "pueued"), deps.SupervisorOptions)
	if err != nil {
		t.Fatalf("bind healthy private supervisor fixture: %v", err)
	}
	owner.Listen(t, client.Binding().Endpoint)
	return store, deps, client, owner
}

func newColdSupervisorProbeTestFixture(t *testing.T) (*taskdir.Store, Dependencies, *componentfixture.Owner) {
	t.Helper()
	owner := componentfixture.New(t, componentfixture.Finite)
	root := owner.Root()
	store, err := taskdir.InitStore(root)
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(owner.Base(), "bundle")
	clientPath := filepath.Join(bundle, "pueue")
	daemonPath := filepath.Join(bundle, "pueued")
	probeprogram.Pair(t, store.RootID, clientPath, daemonPath)
	options := pueue.Options{ObservationTimeout: 10 * time.Second, WaitForPendingClose: true}
	t.Logf("cold supervisor probe fixture root=%s", root)
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), InitialSupervisorExecutable: clientPath, SupervisorOptions: options}
	return store, deps, owner
}

func withSupervisorProbeRouting(t *testing.T, deps Dependencies, owner *componentfixture.Owner) Dependencies {
	t.Helper()
	deps.ownerRouting = componentrouting.New(t, owner, deps.InitialSupervisorExecutable, deps.SupervisorOptions, openNativeSupervisorStore)
	return deps
}

func TestInfrastructureRoutingDependencyPreservesCommandChoice(t *testing.T) {
	route := &componentrouting.Route{}
	deps := Dependencies{ownerRouting: route, Environment: []string{}}
	deps = deps.withCapturedEnvironmentContext(t.Context()).normalized()
	storeDeps := deps.storeDependencies()
	if deps.infrastructureRouting() != route || storeDeps.infrastructureRouting() != route {
		t.Fatal("command capture, normalization or store narrowing replaced the selected route")
	}
	deps.ownerRouting = nil
	if storeDeps.infrastructureRouting() != route {
		t.Fatal("changing the command copy replaced the held store dependency choice")
	}
	for _, selected := range []supervisorconfiguration.OwnerRouting{deps.infrastructureRouting(), deps.storeDependencies().infrastructureRouting()} {
		if selected != infrastructurehost.NewRouting(deps.invocationSource, deps.RunnerExecutable) {
			t.Fatal("nil routing dependency lost native invocation routing")
		}
	}
}

func assertSupervisorProbeTestNoAdmissionAuthority(t *testing.T, store *taskdir.Store) {
	t.Helper()
	if _, _, err := inspectiongroup.ReadGroupHead(t.Context(), store); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("supervisor preparation created inspection authority: %v", err)
	}
	inspectiontasks.RequireNone(t, store)
}

func TestComponentSupervisorSetupReturnsProductionDependenciesWithoutGrants(t *testing.T) {
	_, deps, _ := newSupervisorProbeTestFixture(t)
	options := deps.SupervisorOptions
	if options.DaemonStartGuard != nil || options.PrivateGenerationGuard != nil || options.DaemonWaitOwner != nil {
		t.Fatal("component setup leaked its explicit ports into production Dependencies")
	}
}
