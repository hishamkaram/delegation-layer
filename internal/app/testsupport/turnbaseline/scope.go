package turnbaseline

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/guardianbinding"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/baselinegit"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	lineagefixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/lineage"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/scratchinventory"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testpipe"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/worktreegate"
	guardiancontainment "github.com/hishamkaram/delegation-layer/internal/guardian/containment"
	guardianlaunchgate "github.com/hishamkaram/delegation-layer/internal/guardian/launchgate"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	guardianclient "github.com/hishamkaram/delegation-layer/internal/guardian/workerclient"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"

	"github.com/hishamkaram/delegation-layer/internal/app/workerchild"

	"github.com/hishamkaram/delegation-layer/internal/app/lifetimechannel"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/guardian"
	guardianfixture "github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacetaskuse "github.com/hishamkaram/delegation-layer/internal/workspaces/taskuse"
)

// Only fixture observations live here. Workspace journals, execution and the
// production guardian retain their existing mutation and lifecycle authority.
type nativeBaselineTask struct {
	launch       Launch
	lineage      lineagefixture.Repository
	resource     *workspaceresource.Resource
	registration registrationcontract.Registration
	turn         lineagefixture.Turn
	td           *taskdir.TaskDir
	profile      providerprofile.PreparedProfile
	starts       atomic.Int32
}

const baselineOddPath = "odd\tline\nü.txt"

func newNativeBaselineTask(t *testing.T, launch Launch) *nativeBaselineTask {
	t.Helper()
	lineage := lineagefixture.New(t)
	resource, registration := lineage.ProvisionedChild(t, lineage.Main)
	template, _ := lifecyclefixture.NewAppTaskInStore(t, lineage.Store, strings.Repeat("c", 32), false, nil)
	t.Cleanup(func() { testpipe.CheckClose(t, template.Close()) })
	request, metadata, err := template.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	req, meta := *request, *metadata
	meta.SupervisorConfig.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	meta.SupervisorConfig.ClientSHA256, meta.SupervisorConfig.DaemonSHA256 = "", ""
	req.TaskID, meta.TaskID = resource.Request().TaskID, resource.Request().TaskID
	req.CanonicalCwd = registration.CanonicalCwd
	admission := usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: req.TaskID, SHA256: req.BriefSHA256}
	reservation, err := resource.Reserve(lineage.Scope.Context, admission)
	if err != nil {
		t.Fatal(err)
	}
	req.Workspace = &taskworkspace.WorkspaceBinding{ID: resource.Request().WorkspaceID, Reservation: reservation.Sequence, RequestSHA256: admission.SHA256, BudgetNanos: int64(time.Minute)}
	subject, err := workspacetaskuse.TaskSubject(req)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordCaptureObligationWithBudget(lineage.Scope.Context, reservation, subject, int64(time.Minute)); err != nil {
		t.Fatal(err)
	}
	// tee consumes the finite saved brief, writes turn files and returns the
	// same nonempty answer to the fixture predicate. No paid provider is used.
	meta.ProviderExecutable, err = filepath.EvalSymlinks("/usr/bin/tee")
	if err != nil {
		t.Fatal(err)
	}
	td, err := lineage.Store.CreateTask(req.TaskID, &req, []byte("brief"), &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testpipe.CheckClose(t, td.Close()) })
	prepareBaselineBudgetReceipt(t, td, meta.SupervisorConfig)
	return &nativeBaselineTask{
		launch:  launch,
		lineage: lineage, resource: resource, registration: registration, td: td,
		turn:    lineagefixture.Turn{Request: req, Reservation: reservation, Subject: subject},
		profile: baselineProfile(req, meta),
	}
}

func baselineProfile(req taskspec.TaskRecord, meta metarecord.MetaRecord) providerprofile.PreparedProfile {
	return providerprofile.PreparedProfile{
		Plan:            execution.Plan{Executable: meta.ProviderExecutable, Arguments: []string{"turn.txt", baselineOddPath}, Directory: req.CanonicalCwd, Predicate: meta.Predicate},
		ObservedVersion: meta.ProviderVersion, Effective: meta.EffectiveConfig,
	}
}

// A numeric receipt lets the real budgetStopper use the task stop journal.
// PrepareAppBudgetRecords also creates a start guard, so it cannot precede
// the runner under test. Only submission records are prepared here.
func prepareBaselineBudgetReceipt(t *testing.T, td *taskdir.TaskDir, supervisor supervisorref.SupervisorRef) {
	t.Helper()
	permit, err := td.PrepareSubmission(supervisor)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	submission, err := td.ReadSubmission()
	if err != nil {
		t.Fatal(err)
	}
	ref := submission.Supervisor
	if err = td.RecordSupervisorReceipt(supervisorreceipt.SupervisorReceipt{
		SchemaVersion: task.SchemaVersion, RootID: submission.RootID, TaskID: submission.TaskID,
		SpecSHA256: submission.SpecSHA256, MetaSHA256: submission.MetaSHA256, NumericTaskID: 7, Label: submission.Label,
		ConfigPath: ref.ConfigPath, ConfigDigest: ref.ConfigDigest, Endpoint: ref.Endpoint, ObservedVersion: ref.ObservedVersion,
		ClientExecutable: ref.ClientExecutable, ClientSHA256: ref.ClientSHA256, ResolvedConfigSHA256: ref.ResolvedConfigSHA256,
		ExecutableIdentity: ref.ExecutableIdentity, DaemonExecutable: ref.DaemonExecutable, DaemonSHA256: ref.DaemonSHA256,
		ResolutionOS: ref.ResolutionOS, ResolutionHome: ref.ResolutionHome, ResolutionDataLocal: ref.ResolutionDataLocal,
		ResolutionConfig: ref.ResolutionConfig, ResolutionRuntime: ref.ResolutionRuntime, ResolutionUsername: ref.ResolutionUsername, ResolutionCwd: ref.ResolutionCwd,
	}); err != nil {
		t.Fatal(err)
	}
}

func (f *nativeBaselineTask) dependencies() Options {
	return Options{
		Environment: os.Environ(),
		ExecutionHooks: execution.Hooks{Start: func(command *exec.Cmd) error {
			f.starts.Add(1)
			return command.Start()
		}},
	}
}

func (f *nativeBaselineTask) run(child *workerchild.Child, deps Options) commandcapture.Result {
	return f.launch(f.lineage.Store, f.td, &f.turn.Request, f.profile, child, deps)
}

func (f *nativeBaselineTask) baselineTemp(t *testing.T, parent string) string {
	t.Helper()
	path := filepath.Join(parent, "baseline-tmp")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", path)
	return path
}

// Configure only records the exact exec.Cmd that execution later waits. All
// native behavior is forwarded to the separately opened production handle.
type baselineCommandWitness struct {
	*lifetime.Scope
	mu       sync.Mutex
	commands []*exec.Cmd
}

func (w *baselineCommandWitness) Configure(command *exec.Cmd) error {
	w.mu.Lock()
	w.commands = append(w.commands, command)
	w.mu.Unlock()
	return w.Scope.Configure(command)
}

type baselineGuardian struct {
	client      *guardianclient.WorkerClient
	child       *workerchild.Child
	witness     *baselineCommandWitness
	owner       *lineagefixture.Guardian
	workerInput *os.File
	done        chan struct{}
	err         error // published by closing done
}

// Compose the production state loader, guardian and worker client. The finite
// cat worker stands in for the app caller; guardian owns its one Start/Wait.
// The guardian binds this test process, so it is the only process owner until
// it joins: lineage queries are refused for that whole window.
func (f *nativeBaselineTask) guardian(t *testing.T, budget time.Duration) *baselineGuardian {
	t.Helper()
	state, err := guardianbinding.Load(f.lineage.Store, runnerargs.Values{TaskID: f.td.TaskID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testpipe.CheckClose(t, state.Close()) })
	binding := state.Options()
	deadline := time.Now().Add(budget)
	parent, connection := net.Pipe()
	input, writer := testpipe.New(t)
	worker := exec.Command("/bin/cat")
	worker.Stdin = input
	ready := make(chan struct{})
	f.lineage.Guardian.SetActive(true)
	owner, err := guardian.New(guardiansetup.Options{
		RootID: f.lineage.Store.RootID, TaskID: f.td.TaskID, OwnerKind: binding.OwnerKind, Deadline: deadline,
		Records: binding.Records, AcquireOwner: binding.AcquireOwner, ReconcileOwned: binding.ReconcileOwned,
		Connection: parent, Worker: worker,
		StartWorker: func(command *exec.Cmd) error {
			startErr := command.Start()
			if startErr == nil {
				close(ready)
			}
			return startErr
		},
	})
	if err != nil {
		f.lineage.Guardian.SetActive(false)
		t.Fatal(err)
	}
	fixture := &baselineGuardian{owner: f.lineage.Guardian, workerInput: writer, done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.WithoutCancel(f.lineage.Scope.Context))
	go func() { fixture.err = owner.Run(ctx); close(fixture.done) }()
	t.Cleanup(func() {
		testpipe.CheckClose(t, writer.Close())
		if fixture.child != nil {
			testpipe.CheckClose(t, fixture.child.Close())
		}
		guardianfixture.CloseConnection(t, connection)
		guardianfixture.CloseConnection(t, parent)
		cancel()
		<-fixture.done
		fixture.owner.SetActive(false)
	})
	select {
	case <-ready:
	case <-fixture.done:
		t.Fatalf("guardian setup: %v", fixture.err)
	case <-time.After(hanglimit.Duration):
		t.Fatal("native guardian never started its worker")
	}
	fixture.child, fixture.witness, fixture.client = f.connectBaselineWorker(t, connection)
	return fixture
}

func (f *nativeBaselineTask) connectBaselineWorker(t *testing.T, connection net.Conn) (*workerchild.Child, *baselineCommandWitness, *guardianclient.WorkerClient) {
	t.Helper()
	registration, intent, err := workerchild.ReadRecords(f.td)
	if err != nil {
		t.Fatal(err)
	}
	deadline, err := time.Parse(time.RFC3339Nano, registration.Deadline)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := lifetimeplan.NewPlan(lifetimebackend.Kind(intent.ScopeKind), lifetimebackend.Assurance(intent.Assurance), intent.ScopePlan)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := lifetime.NewRef(lifetimebackend.Kind(registration.ScopeKind), lifetimebackend.Assurance(registration.Assurance), registration.ScopeID)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := lifetime.OpenRegistered(plan, ref)
	if err != nil {
		t.Fatal(err)
	}
	witness := &baselineCommandWitness{Scope: scope}
	client, err := guardianclient.NewWorkerClient(connection, witness, f.td.TaskID, deadline, guardianlaunchgate.NewLaunchGateFactory(f.lineage.Scope.Runner))
	if err != nil {
		t.Fatal(errors.Join(err, guardiancontainment.ReleaseScopeUncanceled(context.Background(), witness)))
	}
	return workerchild.Bind(client, deadline), witness, client
}

func (g *baselineGuardian) finish(t *testing.T) error {
	t.Helper()
	testpipe.CheckClose(t, g.workerInput.Close())
	select {
	case <-g.done:
		g.owner.SetActive(false)
		return g.err
	case <-time.After(hanglimit.Duration):
		t.Fatal("native guardian did not finalize and join its worker")
		return nil
	}
}

// A nondeadline guardian joins its finite cat worker's ordinary exit; no
// fixture process claimed the worker's process owner.
func assertBaselineWorkerExited(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	wait, err := td.ReadLifetimeWorkerWait()
	if err != nil || wait.Result != lifetimerecord.LifetimeWorkerWaitSuccess || wait.ExitCode == nil || *wait.ExitCode != 0 {
		t.Fatalf("native guardian did not join an ordinary worker exit: %+v, %v", wait, err)
	}
}

func (f *nativeBaselineTask) assertRefused(t *testing.T, owner *baselineGuardian, result commandcapture.Result) {
	t.Helper()
	if result.Response.Outcome == nil || result.Response.Publication != task.PublicationRejected.String() {
		t.Fatalf("baseline failure launched or failed to reject: starts=%d result=%+v err=%v", f.starts.Load(), result.Response, result.Err)
	}
	f.assertNeverLaunched(t, owner.child)
}

func (f *nativeBaselineTask) assertNeverLaunched(t *testing.T, child *workerchild.Child) {
	t.Helper()
	inspection, err := f.td.Inspect()
	if err != nil || inspection.StartedExists || f.starts.Load() != 0 {
		t.Fatalf("refused launch has a provider start: inspection=%+v starts=%d err=%v", inspection, f.starts.Load(), err)
	}
	f.assertNoBaselineJournal(t)
	replay := f.run(child, f.dependencies())
	causeassert.Require(t, "baseline refusal replay", replay.Err, task.ErrAlreadyStarted)
	if replay.Code == 0 || f.starts.Load() != 0 {
		t.Fatalf("baseline refusal replay: starts=%d code=%d err=%v", f.starts.Load(), replay.Code, replay.Err)
	}
}

func (f *nativeBaselineTask) baselineRef() string {
	return workspacetaskuse.ManagedBaselineRef(f.lineage.Store.RootID, f.resource.Request().WorkspaceID, f.turn.Reservation.Sequence)
}

func (f *nativeBaselineTask) assertNoBaselineJournal(t *testing.T) {
	t.Helper()
	if _, err := f.resource.TurnBaseline(f.lineage.Scope.Context, f.turn.Reservation.Sequence); !task.RecordAbsent(err) {
		t.Fatalf("refused launch published a baseline: %v", err)
	}
}

// The ref query is an independent native launch, so it runs only after the
// guardian joins. The fixture guardian captures nothing after the runner
// returns, so the deferred absence still describes the refused launch.
func (f *nativeBaselineTask) assertNoBaselineRef(t *testing.T) {
	t.Helper()
	if got := f.lineage.GitIn(t, f.lineage.Main, "for-each-ref", "--format=%(refname)", f.baselineRef()); got != "" {
		t.Fatalf("refused launch pinned a baseline: %s", got)
	}
}

func ManagedTurnBaselineExpiredRunnerRefusesProvider(t *testing.T, launch Launch) {
	fixture := newNativeBaselineTask(t, launch)
	scratch := fixture.baselineTemp(t, fixture.lineage.Root)
	owner := fixture.guardian(t, time.Minute)
	// Inject the already elapsed runner deadline at its fixed input boundary;
	// the live guardian remains available to acknowledge the canonical stop.
	deadline := time.Now().Add(-time.Second)
	expired := workerchild.Bind(owner.client, deadline)
	result := fixture.run(expired, fixture.dependencies())
	fixture.assertRefused(t, owner, result)
	scratchinventory.RequireEmpty(t, scratch)
	owner.witness.mu.Lock()
	commands := len(owner.witness.commands)
	owner.witness.mu.Unlock()
	if commands != 0 {
		t.Fatalf("expired runner entered %d native commands", commands)
	}
	if err := owner.finish(t); err != nil {
		t.Fatalf("expired runner guardian finalization: %v", err)
	}
	fixture.assertNoBaselineRef(t)
	assertBaselineStop(t, fixture, deadline)
	assertBaselineStopAcknowledged(t, fixture.td)
}

func ManagedTurnBaselineScratchInsideCheckoutRefusesProvider(t *testing.T, launch Launch) {
	fixture := newNativeBaselineTask(t, launch)
	scratch := fixture.baselineTemp(t, fixture.registration.CheckoutPath)
	owner := fixture.guardian(t, time.Minute)
	result := fixture.run(owner.child, fixture.dependencies())
	fixture.assertRefused(t, owner, result)
	scratchinventory.RequireEmpty(t, scratch)
	diagnostic, err := os.ReadFile(filepath.Join(fixture.td.Dir, "raw", "stderr"))
	if err != nil || !strings.Contains(string(diagnostic), gitrepocontract.ErrInvalidGitContext.Error()) {
		t.Fatalf("runner lost the explicit scratch refusal: %q, %v", diagnostic, err)
	}
	if err = owner.finish(t); err != nil {
		t.Fatalf("scratch refusal guardian completion: %v", err)
	}
	assertBaselineWorkerExited(t, fixture.td)
	fixture.assertNoBaselineRef(t)
	// The runner persists the preflight diagnostic in its seal; the writer's
	// typed cause must also survive cleanup, rather than become os.Remove's error.
	// Its lineage Git is an independent launch, so it runs after the guardian.
	if err = fixture.lineage.ObserveBaseline(fixture.turn.Request, os.Environ()); !errors.Is(err, gitrepocontract.ErrInvalidGitContext) {
		t.Fatalf("overlapping scratch lost its typed cause: %v", err)
	}
	scratchinventory.RequireEmpty(t, scratch)
}

func assertBaselineStop(t *testing.T, fixture *nativeBaselineTask, deadline time.Time) *lifetimerecord.LifetimeWorkerWaitRecord {
	t.Helper()
	request, err := fixture.td.ReadStopRequest("budget")
	if err != nil || request.Cause != "budget" || request.Deadline != deadline.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("canonical task deadline stop = %+v, %v", request, err)
	}
	termination, err := fixture.td.ReadLifetimeTermination()
	if err != nil || !termination.ScopeEmpty || termination.Cause != lifetimerecord.LifetimeTerminationBudget {
		t.Fatalf("native termination is not independently empty: %+v, %v", termination, err)
	}
	wait, err := fixture.td.ReadLifetimeWorkerWait()
	if err != nil || wait.ChildPID <= 0 || wait.WorkerSHA256 == "" {
		t.Fatalf("native guardian did not persist exact worker Wait: %+v, %v", wait, err)
	}
	t.Logf("native budget proof: request=%+v termination=%+v worker_wait=%+v", request, termination, wait)
	return wait
}

func assertBaselineStopAcknowledged(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	reply, err := td.ReadStopReply("budget")
	if err != nil || !reply.Acknowledged || reply.Action != "terminate" {
		t.Fatalf("native task stop was not acknowledged: %+v, %v", reply, err)
	}
}

func ManagedTurnBaselineDeadlineDuringGitStopsAndJoins(t *testing.T, launch Launch) {
	const mode = "--baseline-deadline-worker"
	if args := flag.Args(); len(args) == 2 && args[0] == mode {
		runBaselineDeadlineWorker(t, args[1], launch)
		return
	}
	fixture := newNativeBaselineTask(t, launch)
	scratch := fixture.baselineTemp(t, fixture.lineage.Root)
	shim := baselinegit.Install(t, fixture.lineage.Root, fixture.baselineRef())
	baselinegit.Hold(t, shim)
	// The guardian is a Linux subreaper. Git must be a child of the real
	// worker, or the guardian can reap Git before the worker's Cmd.Wait.
	worker := exec.Command(fixture.lineage.Scope.Runner, "-test.run=^"+t.Name()+"$", "-test.count=1", "-test.v", "--", mode, fixture.td.TaskID)
	worker.Dir = fixture.lineage.Store.Root
	var output bytes.Buffer
	worker.Stdout, worker.Stderr = &output, &output
	deadline := fixture.runDeadlineGuardian(t, worker)
	t.Logf("deadline worker:\n%s", output.String())
	if worker.ProcessState == nil || !worker.ProcessState.Success() {
		t.Fatalf("deadline worker did not complete its Git assertions: %v", worker.ProcessState)
	}
	fixture.assertNoBaselineRef(t)
	wait := assertBaselineStop(t, fixture, deadline)
	if wait.ChildPID != worker.ProcessState.Pid() || wait.Result != lifetimerecord.LifetimeWorkerWaitSuccess || wait.ExitCode == nil || *wait.ExitCode != 0 {
		t.Fatalf("guardian did not join the deadline worker PID %d: %+v", worker.ProcessState.Pid(), wait)
	}
	if reply, replyErr := fixture.td.ReadStopReply("budget"); task.RecordAbsent(replyErr) {
		t.Log("stop reply absent; native budget termination is independently durable")
	} else if replyErr != nil || !reply.Acknowledged || reply.Action != "terminate" {
		t.Fatalf("invalid budget stop reply: %+v, %v", reply, replyErr)
	}
	scratchinventory.RequireEmpty(t, scratch)
}

func (f *nativeBaselineTask) runDeadlineGuardian(t *testing.T, worker *exec.Cmd) time.Time {
	t.Helper()
	state, err := guardianbinding.Load(f.lineage.Store, runnerargs.Values{TaskID: f.td.TaskID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testpipe.CheckClose(t, state.Close()) })
	binding := state.Options()
	parent, childFile, err := lifetimechannel.Pair()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		testpipe.CheckClose(t, childFile.Close())
		guardianfixture.CloseConnection(t, parent)
	})
	worker.ExtraFiles = []*os.File{childFile}
	waited := make(chan struct{})
	deadline := time.Now().Add(10 * time.Second)
	owner, err := guardian.New(guardiansetup.Options{
		RootID: f.lineage.Store.RootID, TaskID: f.td.TaskID, OwnerKind: binding.OwnerKind, Deadline: deadline,
		Records: binding.Records, AcquireOwner: binding.AcquireOwner, ReconcileOwned: binding.ReconcileOwned,
		Connection: parent, Worker: worker,
		StartWorker: func(command *exec.Cmd) error {
			startErr := command.Start()
			testpipe.CheckClose(t, childFile.Close())
			return startErr
		},
		WaitWorker: func(command *exec.Cmd) error {
			defer close(waited)
			return command.Wait()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(f.lineage.Scope.Context))
	done := make(chan struct{})
	f.lineage.Guardian.SetActive(true)
	go func() { err = owner.Run(ctx); close(done) }()
	defer func() {
		cancel()
		<-done
		f.lineage.Guardian.SetActive(false)
	}()
	select {
	case <-done:
	case <-waited:
		select {
		case <-done:
		case <-time.After(hanglimit.Duration):
			t.Fatal("deadline guardian did not finalize after worker exit")
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("deadline guardian never joined its worker")
	}
	t.Logf("deadline guardian joined: %v", err)
	return deadline
}

func openBaselineDeadlineTask(t *testing.T, taskID string, launch Launch) *nativeBaselineTask {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	store, err := taskdir.OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testpipe.CheckClose(t, store.Close()) })
	td, err := store.OpenTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testpipe.CheckClose(t, td.Close()) })
	req, meta, err := td.PreparedRecords()
	if err != nil || req.Workspace == nil {
		t.Fatalf("read managed task for deadline worker: %v", err)
	}
	scope := worktreegate.New(t)
	resource, err := workspaceresource.LoadResource(scope.Context, store, req.Workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testpipe.CheckClose(t, resource.Close()) })
	reservation, err := resource.Reservation(scope.Context)
	if err != nil || reservation.Sequence != req.Workspace.Reservation {
		t.Fatalf("read managed reservation for deadline worker: %v", err)
	}
	return &nativeBaselineTask{
		launch:  launch,
		lineage: lineagefixture.Repository{Store: store, Scope: scope}, resource: resource, td: td,
		turn: lineagefixture.Turn{Request: *req, Reservation: reservation}, profile: baselineProfile(*req, *meta),
	}
}

func baselineWorkerFIFO(t *testing.T, name string) *os.File {
	t.Helper()
	file, err := os.OpenFile(os.Getenv(name), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { testpipe.CheckClose(t, file.Close()) })
	return file
}

func runBaselineDeadlineWorker(t *testing.T, taskID string, launch Launch) {
	t.Helper()
	conn, err := lifetimechannel.FromFD(lifetimechannel.ChildFD)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { guardianfixture.CloseConnection(t, conn) })
	fixture := openBaselineDeadlineTask(t, taskID, launch)
	child, witness, _ := fixture.connectBaselineWorker(t, conn)
	t.Cleanup(func() { testpipe.CheckClose(t, child.Close()) })
	scratch := os.TempDir()
	shim := baselinegit.Recorded()
	ready := baselineWorkerFIFO(t, "DELEGATE_BASELINE_READY_FIFO")
	hold := baselineWorkerFIFO(t, "DELEGATE_BASELINE_HOLD_FIFO")
	before := make(chan scratchinventory.Inventory, 1)
	deps := fixture.dependencies()
	deps.ExecutionHooks.Event = func(event string) {
		if event == "start-entry" {
			before <- scratchinventory.Read(scratch)
		}
	}
	done := make(chan commandcapture.Result, 1)
	go func() { done <- fixture.run(child, deps) }()
	// Cleanup releases the barrier on every assertion failure and joins the
	// runner before any fixture resource or task directory can be closed.
	joined := false
	t.Cleanup(func() {
		if _, err := io.WriteString(hold, "release\n"); err != nil {
			t.Error(err)
		}
		if !joined {
			<-done
		}
	})
	if early, finished := awaitBaselineGitEntry(t, ready, done); finished {
		joined = true
		t.Fatalf("runner ended before baseline Git acknowledged entry: code=%d err=%v", early.Code, early.Err)
	}
	fixture.assertNoBaselineJournal(t)
	if err := shim.HeldRefAbsent(); err != nil {
		t.Fatal(err)
	}
	invocationScratch := scratchinventory.RequireInvocation(t, scratch, before)
	var result commandcapture.Result
	select {
	case result = <-done:
		joined = true
	case <-time.After(hanglimit.Duration):
		t.Fatal("task deadline did not join baseline Git within the independent watchdog")
	}
	assertBaselineDeadlineDisposition(t, result)
	fixture.assertNeverLaunched(t, child)
	assertBaselineGitWait(t, witness, invocationScratch)
	scratchinventory.RequireEmpty(t, scratch)
}

// The guardian and execution share one deadline. Either a successful stop
// handshake seals rejection, or guardian closure leaves a control error and
// unknown publication. Neither replaces the native stop and exact Wait proof.
func assertBaselineDeadlineDisposition(t *testing.T, result commandcapture.Result) {
	t.Helper()
	if result.Err == nil {
		if result.Response.Outcome == nil || result.Response.Publication != task.PublicationRejected.String() {
			t.Fatalf("deadline did not reject the unstarted provider: %+v", result.Response)
		}
	} else if result.Code == 0 {
		t.Fatalf("deadline control failure returned success: %v", result.Err)
	}
	t.Logf("deadline runner result: code=%d publication=%s err=%v", result.Code, result.Response.Publication, result.Err)
}

func awaitBaselineGitEntry(t *testing.T, ready *os.File, done <-chan commandcapture.Result) (commandcapture.Result, bool) {
	t.Helper()
	entered := make(chan error, 1)
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		var token [5]byte
		_, err := io.ReadFull(ready, token[:])
		if err == nil && string(token[:]) != "ready" {
			err = errors.New("invalid baseline Git acknowledgement")
		}
		entered <- err
	}()
	t.Cleanup(func() {
		testpipe.CheckClose(t, ready.Close())
		<-exited
	})
	select {
	case err := <-entered:
		if err != nil {
			t.Fatal(err)
		}
	case result := <-done:
		return result, true
	case <-time.After(hanglimit.Duration):
		t.Fatal("native baseline Git did not acknowledge entry")
	}
	return commandcapture.Result{}, false
}

func assertBaselineGitWait(t *testing.T, witness *baselineCommandWitness, invocationScratch string) {
	t.Helper()
	witness.mu.Lock()
	defer witness.mu.Unlock()
	matched := 0
	for _, command := range witness.commands {
		if !strings.Contains(strings.Join(command.Args, " "), "add --sparse -A") {
			continue
		}
		matched++
		assertJoinedBaselineGit(t, command, invocationScratch)
	}
	if matched != 1 {
		t.Fatalf("joined %d baseline add commands, want exactly one", matched)
	}
}

func assertJoinedBaselineGit(t *testing.T, command *exec.Cmd, invocationScratch string) {
	t.Helper()
	if command.Process == nil || command.ProcessState == nil || command.ProcessState.Pid() != command.Process.Pid {
		t.Fatal("baseline Git has no joined exec.Cmd.Wait result")
	}
	status, ok := command.ProcessState.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() {
		t.Fatalf("blocked baseline Git did not terminate natively: %v", command.ProcessState)
	}
	indexes := 0
	for _, variable := range command.Env {
		if index, present := strings.CutPrefix(variable, "GIT_INDEX_FILE="); present {
			indexes++
			if filepath.Dir(index) != invocationScratch {
				t.Fatalf("joined Git used scratch %q, want the acknowledged invocation %q", index, invocationScratch)
			}
		}
	}
	if indexes != 1 {
		t.Fatalf("joined Git has %d private index bindings, want exactly one", indexes)
	}
	t.Logf("baseline Git exact joined Wait: pid=%d state=%s", command.ProcessState.Pid(), command.ProcessState)
}
