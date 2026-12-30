package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	probelog "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"

	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/continuationseed"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	executablefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	tasksessionref "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
	taskpriortermination "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priortermination"
	tasksuccessorrequest "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorrequest"
	tasksuperroute "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// This is public component protocol coverage. The explicit setup owner joins
// finite CLI/daemon commands and the Go endpoint; no native placement or
// provider execution is represented by the fake supervisor's empty queue.
type publicContinuationFixture struct {
	store                              *taskdir.Store // Borrowed until the component owner closes it.
	owner                              *componentfixture.Owner
	deps                               Dependencies
	client                             *pueue.Client
	clientC, daemonC, clientD, daemonD string
	seed                               *taskdir.TaskDir
	seedData                           continuationseed.Snapshot
	workErr                            error
}

func TestPublicContinuationPublishedLegacyPair(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"client bytes", "missing client", "missing clients"} {
		t.Run(change, func(t *testing.T) {
			f := newPublicContinuationFixture(t)
			f.assertNoInventory(t)
			receipt := testfile.Read(t, filepath.Join(f.owner.Root(), ".supervisor", "ordinary-scheduling.json"))
			daemonInfo, err := os.Stat(f.daemonC)
			if err != nil {
				t.Fatal(err)
			}
			expectedRuntime := f.changePublishedClient(t, change)
			result := runCommand(Arguments{Values: commandinput.Values{Command: "continue", Root: f.owner.Root(), TaskID: f.seed.TaskID, Config: taskrequest.TaskConfig{Budget: "1m"}}}, f.deps)
			f.workErr = result.err
			response := publicContinuationResponse(t, result)
			f.assertDaemonUnchanged(t, daemonInfo)
			if change == "missing clients" {
				f.assertRefused(t, result, response, receipt)
				return
			}
			f.assertCreated(t, result, response, expectedRuntime)
		})
	}
}

func (f *publicContinuationFixture) changePublishedClient(t *testing.T, change string) supervisorref.SupervisorRef {
	t.Helper()
	if change == "client bytes" {
		replacement := f.clientC + ".replacement"
		executablefixture.WriteExecutable(t, replacement, publicContinuationClient+"\n# compatible replacement client\n")
		if err := os.Rename(replacement, f.clientC); err != nil {
			t.Fatal(err)
		}
		return f.expectedRuntime(f.clientC, f.daemonC)
	}
	if err := os.Remove(f.clientC); err != nil {
		t.Fatal(err)
	}
	if change == "missing clients" {
		if err := os.Remove(f.clientD); err != nil {
			t.Fatal(err)
		}
	}
	return f.expectedRuntime(f.clientD, f.daemonD)
}

// Expected transport comes from this fixture's selected installed paths and
// canonical config, independently of the scheduling receipt under test.
func (f *publicContinuationFixture) expectedRuntime(client, daemon string) supervisorref.SupervisorRef {
	binding := f.client.Binding()
	binding.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	binding.ClientExecutable, binding.DaemonExecutable = client, daemon
	binding.ClientSHA256, binding.DaemonSHA256 = "", ""
	return binding
}

func newPublicContinuationFixture(t *testing.T) *publicContinuationFixture {
	t.Helper()
	f := &publicContinuationFixture{owner: componentfixture.New(t, componentfixture.Finite)}
	// Registered before any Start. A failed canonical closure suppresses
	// path removal while independently owned finite resources still close.
	t.Cleanup(func() { f.owner.CleanupFinite(t, f.closeWork, f.workErr) })
	f.clientC, f.daemonC = writePublicContinuationPair(t, f.owner.Base(), "C")
	f.clientD, f.daemonD = writePublicContinuationPair(t, f.owner.Base(), "D")
	f.deps = fixtureContinuationDependencies(t, nil, f.clientD)
	f.deps.Environment = []string{"PATH=/usr/bin:/bin"}
	f.deps.SupervisorOptions = pueue.Options{Environment: f.deps.Environment, ObservationTimeout: 10 * time.Second, WaitForPendingClose: true}
	f.deps.RunnerExecutable = applaunch.Executable(t)
	store, err := taskdir.InitStoreWithPredicates(f.owner.Root(), f.deps.Catalog.Registry())
	f.store = store
	f.owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	f.client, err = f.owner.BindPrivate(ctx, f.clientC, f.daemonC, f.deps.SupervisorOptions)
	f.workErr = err
	if err != nil {
		t.Fatal(err)
	}
	f.owner.Listen(t, f.client.Binding().Endpoint)
	if err = supervisorscheduling.EnsureAdmissionSchedulingContext(ctx, f.owner.Root(), f.client); err != nil {
		t.Fatal(err)
	}
	f.createSeed(t, f.client.Binding())
	return f
}

func (f *publicContinuationFixture) createSeed(t *testing.T, saved supervisorref.SupervisorRef) {
	t.Helper()
	ids, err := f.store.TaskIDs(t.Context())
	if err != nil || len(ids) != 0 {
		t.Fatalf("seed inventory=%v err=%v", ids, err)
	}
	workspace := filepath.Join(f.owner.Base(), "workspace")
	if err = os.Mkdir(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	brief := []byte("continue this fixture session")
	request, err := admissionrequest.BuildRequest(f.store.RootID, strings.Repeat("a", 32), "fixture:test", workspace, taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}, brief, nil)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := f.deps.Catalog.Candidate(request, f.deps.Environment)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := admissionprofile.ProfileForAdmission(candidate, request, false)
	if err != nil {
		t.Fatal(err)
	}
	// The fixture ReadyCandidate has no launch scope. Its factory explicitly
	// records the same isolated scope that owns this component invocation.
	profile.Plan.Environment = slices.Clone(f.deps.Environment)
	meta := tasktaskmeta.NewMeta(request, profile, saved, f.deps.RunnerExecutable, metarecord.RunnerOwnershipManaged, "public-continuation-component")
	f.seed, err = f.store.CreateTask(request.TaskID, &request, brief, &meta)
	f.owner.OwnTask(f.seed)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := fixtureturn.Seal(f.seed, meta.Predicate, "answer\n", func() error {
		return f.seed.RecordProviderIdentity(tasksession.SessionIdentity{Provider: request.Provider, ConversationID: "public-component-session"})
	})
	if err != nil || outcome == nil {
		t.Fatalf("seed outcome=%+v err=%v", outcome, err)
	}
	// Sole seed-data permission mint. The factory performed no submission,
	// native launch or provider turn; start/started bytes are captured DATA.
	f.seedData, err = continuationseed.Capture(f.seed, outcome.Payload.Basename)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Verdict != task.VerdictRejected {
		t.Fatalf("fixture interpreter outcome=%+v", outcome)
	}
}

func publicContinuationResponse(t *testing.T, result commandResult) controlresponse.Envelope {
	t.Helper()
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "continue", &result.response, result.err); err != nil {
		t.Fatal(err)
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	t.Logf("public exit=%d response=%s error=%v", result.code, output.Bytes(), result.err)
	return response
}

func (f *publicContinuationFixture) assertCreated(t *testing.T, result commandResult, response controlresponse.Envelope, expectedRuntime supervisorref.SupervisorRef) {
	t.Helper()
	if result.code != 0 || result.err != nil || response.TaskRecord != "created" || response.TaskID == "" || response.TaskID == f.seed.TaskID || response.Failure != nil {
		t.Fatalf("compatible client did not reach public creation: code=%d response=%+v err=%v", result.code, response, result.err)
	}
	f.assertSuccessorBinding(t, response.TaskID)
	f.assertRuntimeScheduling(t, expectedRuntime)
	if got := testfile.Read(t, filepath.Join(filepath.Dir(f.client.Binding().ConfigPath), "submissions")); string(got) != "add\n" {
		t.Fatalf("submissions=%q", got)
	}
}

func (f *publicContinuationFixture) assertSuccessorBinding(t *testing.T, id string) {
	t.Helper()
	td, err := f.store.OpenTask(id)
	f.owner.OwnTask(td)
	if err != nil {
		t.Fatal(err)
	}
	_, meta, err := td.PreparedRecords()
	if err != nil || meta.SupervisorConfig != f.client.Binding() {
		t.Fatalf("successor durable binding=%+v err=%v", meta, err)
	}
	receipt, err := td.ReadSupervisorReceipt()
	if err != nil || receipt.SupervisorRef() != f.client.Binding() || receipt.NumericTaskID != 7 {
		t.Fatalf("task receipt changed its logical published binding: %+v err=%v", receipt, err)
	}
}

func (f *publicContinuationFixture) assertRuntimeScheduling(t *testing.T, runtime supervisorref.SupervisorRef) {
	t.Helper()
	// Task metadata and its numeric receipt retain logical C. Scheduling
	// owns the runtime Cprime identity and compares the full canonical binding.
	if runtime.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || runtime.ClientSHA256 != "" || runtime.DaemonSHA256 != "" || !supervisorref.SameSupervisorIdentity(runtime, f.client.Binding()) {
		t.Fatalf("runtime lost installed-path transport identity: %+v", runtime)
	}
	recorded, err := supervisorscheduling.OrdinarySchedulingRecorded(f.owner.Root(), runtime)
	if err != nil || !recorded {
		t.Fatalf("scheduling receipt did not record same-daemon Cprime: recorded=%t err=%v", recorded, err)
	}
}

func (f *publicContinuationFixture) assertRefused(t *testing.T, result commandResult, response controlresponse.Envelope, receipt []byte) {
	t.Helper()
	// Failed selected-installation lookup is ErrConfiguration; exitcode.Classify
	// assigns exit 2 before considering its joined ErrBinding cause.
	if result.code != 2 || !errors.Is(result.err, queueprotocol.ErrConfiguration) || !errors.Is(result.err, queueprotocol.ErrBinding) || !errors.Is(result.err, os.ErrNotExist) || response.TaskRecord != "not_created" || response.Failure == nil || response.Failure.Code != "supervisor_setup_failed" || response.Failure.Stage != "prepare-supervisor-executables" || response.Failure.NextAction != "stop_and_report" {
		t.Fatalf("unavailable selected installations lost early refusal mapping: code=%d response=%+v err=%v", result.code, response, result.err)
	}
	f.assertNoContinuationWork(t, response.TaskID)
	if after := testfile.Read(t, filepath.Join(f.owner.Root(), ".supervisor", "ordinary-scheduling.json")); !bytes.Equal(receipt, after) {
		t.Fatal("early refusal changed scheduling receipt")
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(f.client.Binding().ConfigPath), "submissions")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("early refusal submitted work: %v", err)
	}
}

func (f *publicContinuationFixture) assertNoContinuationWork(t *testing.T, candidateID string) {
	t.Helper()
	ids, err := f.store.TaskIDs(t.Context())
	if err != nil || len(ids) != 1 || ids[0] != f.seed.TaskID {
		t.Fatalf("early refusal created successor: ids=%v err=%v", ids, err)
	}
	// A generated candidate ID is not durable creation. The authoritative
	// directory census above must still contain only the original seed.
	if candidateID != "" {
		if err = recordid.ValidateTaskID(candidateID); err != nil {
			t.Fatal(err)
		}
		if _, err = os.Lstat(filepath.Join(f.owner.Root(), "tasks", candidateID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("refused candidate has a durable directory: %v", err)
		}
	}
	helpers, err := f.store.InspectionOperationIDs(t.Context())
	if err != nil || len(helpers) != 0 {
		t.Fatalf("early refusal created inspection helpers: ids=%v err=%v", helpers, err)
	}
}

func (f *publicContinuationFixture) assertDaemonUnchanged(t *testing.T, before os.FileInfo) {
	t.Helper()
	after, err := os.Stat(f.daemonC)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("published daemon changed: %v", err)
	}
	published, found, err := bindingrecord.Read(f.owner.Root())
	if err != nil || !found || published != f.client.Binding() {
		t.Fatalf("public continuation replaced published generation: found=%t binding=%+v err=%v", found, published, err)
	}
	probelog.RequireStarts(t, filepath.Dir(f.client.Binding().ConfigPath), 1)
}

func (f *publicContinuationFixture) assertNoInventory(t *testing.T) {
	t.Helper()
	_, err := os.Lstat(filepath.Join(f.owner.Root(), ".supervisor", "pueue-pair.json"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy fixture has executable inventory: %v", err)
	}
}

func (f *publicContinuationFixture) closeWork(ctx context.Context) (resultErr error) {
	if f.store == nil {
		return nil
	}
	ids, err := f.store.TaskIDs(ctx)
	resultErr = errors.Join(resultErr, err)
	for _, id := range ids {
		if f.seed != nil && id == f.seed.TaskID {
			resultErr = errors.Join(resultErr, f.seedData.Check(f.seed))
			continue
		}
		resultErr = errors.Join(resultErr, f.closePublicTask(ctx, id))
	}
	inspections, err := f.store.InspectionOperationIDs(ctx)
	resultErr = errors.Join(resultErr, err)
	if len(inspections) != 0 {
		resultErr = errors.Join(resultErr, fmt.Errorf("unexpected inspection work retained: %v", inspections))
	}
	workspaces, err := f.store.WorkspaceOperationIDs(ctx)
	resultErr = errors.Join(resultErr, err)
	if len(workspaces) != 0 {
		resultErr = errors.Join(resultErr, fmt.Errorf("unexpected workspace work retained: %v", workspaces))
	}
	return errors.Join(resultErr, ctx.Err())
}

func (f *publicContinuationFixture) closePublicTask(ctx context.Context, id string) (resultErr error) {
	td, err := f.store.OpenTask(id)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	stop, err := td.PrepareStopContext(ctx, strings.Repeat("b", 32), "user", time.Time{})
	if err != nil {
		return err
	}
	if err = errors.Join(stop.Consume(), stop.Release()); err != nil {
		return err
	}
	proven, err := td.ProveUnlaunchedTaskContext(ctx)
	if err != nil || !proven {
		return errors.Join(err, fmt.Errorf("task %s lacks canonical never-launched proof", id))
	}
	return ctx.Err()
}

func writePublicContinuationPair(t *testing.T, base, name string) (string, string) {
	t.Helper()
	dir := filepath.Join(base, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	client, daemon := filepath.Join(dir, "pueue"), filepath.Join(dir, "pueued")
	executablefixture.WriteExecutable(t, client, publicContinuationClient)
	executablefixture.WriteExecutable(t, daemon, `#!/bin/sh
set -eu
[ "${1-}" = -c ]
base=${2%/*}
/bin/mkdir -p "$base/run"
printf '%s\n' "$$" > "$base/run/pueue.pid"
printf '%s\n' started >> "$base/daemon-started"
: > "$base/ready"
# distinct daemon installation `+name+`\n`)
	return client, daemon
}

// Verify the exact no-actor seed contract before any finite supervisor fixture
// is launched: rejected publication is eligible with its observed session,
// recorded launch scope and released runner lease. It is not native closure.
func TestPublicContinuationSeedContract(t *testing.T) {
	f := &publicContinuationFixture{owner: componentfixture.New(t, componentfixture.Finite)}
	t.Cleanup(func() { f.owner.CleanupFinite(t, f.closeWork, f.workErr) })
	f.deps = fixtureContinuationDependencies(t, nil, "/unused/pueue")
	f.deps.Environment = []string{"PATH=/usr/bin:/bin"}
	f.deps.RunnerExecutable = filepath.Join(f.owner.Base(), "runner")
	store, err := taskdir.InitStoreWithPredicates(f.owner.Root(), f.deps.Catalog.Registry())
	f.store = store
	f.owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	digest := taskdigest.ComputeSHA256([]byte("no-actor supervisor fixture"))
	saved := supervisorfixturegeneration.ContinuationSupervisorRef(f.owner.Root(), digest, "unix:"+filepath.Join(f.owner.Base(), "socket"))
	f.createSeed(t, saved)
	request, meta, err := f.seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	if err = tasksuccessorrequest.ValidateContinuationEnvironment(meta); err != nil {
		t.Fatal(err)
	}
	prior, err := tasksessionref.ContinuationPrior(f.seed, request)
	if err != nil || prior.Provider != "fixture:test" || prior.ConversationID != "public-component-session" || prior.PredecessorTaskID != f.seed.TaskID {
		t.Fatalf("observed session=%+v err=%v", prior, err)
	}
	if err = taskpriortermination.PredecessorTerminatedContext(t.Context(), f.owner.Root(), f.seed, request, tasksuperroute.SupervisorOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = f.seedData.Check(f.seed); err != nil {
		t.Fatal(err)
	}
	if waits := f.owner.DaemonWaits(); len(waits) != 0 {
		t.Fatalf("seed contract launched daemon: %v", waits)
	}
}

func TestPublicContinuationDataFaultStillClosesOwnedHandles(t *testing.T) {
	// Entirely no-actor data: t.TempDir owns its eventual removal after the
	// assertion. The real cleanup path must retain it at the fault boundary.
	base := t.TempDir()
	directory, err := os.Open(base)
	if err != nil {
		t.Fatal(err)
	}
	owner := componentfixture.Pinned(base, directory)
	f := &publicContinuationFixture{owner: owner}
	t.Cleanup(func() {
		if closeErr := errors.Join(f.owner.CloseFinite(context.WithoutCancel(t.Context()), f.workErr), directory.Close()); closeErr != nil {
			t.Error(closeErr)
		}
	})
	f.deps = fixtureContinuationDependencies(t, nil, "/unused/pueue")
	f.deps.Environment = []string{"PATH=/usr/bin:/bin"}
	f.deps.RunnerExecutable = filepath.Join(base, "runner")
	store, err := taskdir.InitStoreWithPredicates(owner.Root(), f.deps.Catalog.Registry())
	f.store = store
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	digest := taskdigest.ComputeSHA256([]byte("no-actor supervisor fixture"))
	f.createSeed(t, supervisorfixturegeneration.ContinuationSupervisorRef(owner.Root(), digest, "unix:"+filepath.Join(base, "socket")))
	if err = os.WriteFile(filepath.Join(f.seed.Dir, "unexpected-native-authority"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = f.owner.CloseOwned(t.Context(), f.closeWork, f.workErr); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("changed seed removal error=%v", err)
	}
	if _, err = os.Stat(base); err != nil {
		t.Fatalf("data fault removed namespace: %v", err)
	}
	if _, err = store.PinRootContext(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("data permission blocked independent Store close: %v", err)
	}
}

func TestPublicContinuationUnfinishedWaitRetainsBorrowers(t *testing.T) {
	base := t.TempDir()
	directory, err := os.Open(base)
	if err != nil {
		t.Fatal(err)
	}
	owner := componentfixture.Pinned(base, directory)
	f := &publicContinuationFixture{owner: owner}
	// This completion port is synthetic, with no native PID or placement claim.
	done := make(chan struct{})
	released := false
	t.Cleanup(func() {
		if !released {
			close(done)
		}
		if closeErr := errors.Join(f.owner.CloseFinite(context.WithoutCancel(t.Context()), f.workErr), directory.Close()); closeErr != nil {
			t.Error(closeErr)
		}
	})
	store, err := taskdir.InitStore(owner.Root())
	f.store = store
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	if err = owner.RegisterDaemonWait(owner.Root(), 123, done); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = f.owner.CloseFinite(ctx, f.workErr); !errors.Is(err, context.Canceled) {
		t.Fatalf("unfinished Wait error=%v", err)
	}
	if _, err = store.PinRootContext(t.Context()); err != nil {
		t.Fatalf("unfinished original Wait lost Store borrower: %v", err)
	}
	close(done)
	released = true
	if err = f.owner.CloseFinite(t.Context(), f.workErr); err != nil {
		t.Fatal(err)
	}
	if _, err = store.PinRootContext(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("completed original Wait retained Store: %v", err)
	}
}

func TestPublicContinuationReleaseFaultGatesRemoval(t *testing.T) {
	for _, fault := range []bool{false, true} {
		t.Run(fmt.Sprintf("release fault=%t", fault), func(t *testing.T) {
			f := newPublicContinuationReleaseFixture(t)
			releaseErr := errors.New("bootstrap native release fault")
			if !fault {
				releaseErr = nil
			}
			// Synthetic completed owner ports prove only the fixture removal policy.
			// No bootstrap internals, native processes or native release are fabricated.
			done := make(chan struct{})
			close(done)
			if err := f.owner.RegisterDaemonWait(f.owner.Root(), 123, done); err != nil {
				t.Fatal(err)
			}
			completion := componentfixture.Completion{Done: done, ReleaseFault: func() error { return releaseErr }}
			cleanupErr := f.owner.CloseOwned(t.Context(), f.closeWork, f.workErr, completion)
			f.assertReleaseRemoval(t, releaseErr, cleanupErr)
		})
	}
}

func newPublicContinuationReleaseFixture(t *testing.T) *publicContinuationFixture {
	t.Helper()
	base := t.TempDir()
	directory, err := os.Open(base)
	if err != nil {
		t.Fatal(err)
	}
	owner := componentfixture.Pinned(base, directory)
	f := &publicContinuationFixture{owner: owner, workErr: errors.New("historical command diagnostic")}
	t.Cleanup(func() {
		closeErr := f.owner.CloseFinite(context.WithoutCancel(t.Context()), f.workErr)
		// The successful removal path already closed this exact handle.
		if _, statErr := directory.Stat(); !errors.Is(statErr, os.ErrClosed) {
			closeErr = errors.Join(closeErr, statErr, directory.Close())
		}
		if closeErr != nil {
			t.Error(closeErr)
		}
	})
	store, err := taskdir.InitStore(owner.Root())
	f.store = store
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *publicContinuationFixture) assertReleaseRemoval(t *testing.T, releaseErr, cleanupErr error) {
	t.Helper()
	_, pathErr := os.Lstat(f.owner.Base())
	if releaseErr != nil {
		if pathErr != nil {
			t.Fatalf("bootstrap release fault removed namespace: %v", pathErr)
		}
		if !errors.Is(cleanupErr, releaseErr) {
			t.Fatalf("bootstrap release fault lost at removal gate: %v", cleanupErr)
		}
	} else if cleanupErr != nil || !errors.Is(pathErr, os.ErrNotExist) {
		t.Fatalf("command diagnostic prevented clean removal: cleanup=%v path=%v", cleanupErr, pathErr)
	}
	if _, err := f.store.PinRootContext(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("completed independent Store retained: %v", err)
	}
}

const publicContinuationClient = `#!/bin/sh
set -eu
[ "${1-}" = -c ]
base=${2%/*}
parallel=1
[ -f "$base/parallel-unlimited" ] && parallel=0
groups='"default":{"status":"Running","parallel_tasks":'$parallel'}}'
case "${3-}" in
 --version) printf '%s\n' 'pueue 4.0.4' ;;
 status) [ -f "$base/ready" ]; printf '{"tasks":{},"groups":{%s}\n' "$groups" ;;
 group) printf '{%s\n' "$groups" ;;
 parallel) : > "$base/parallel-unlimited" ;;
 add) if [ "${4-}" = --help ]; then printf '%s\n' '--stashed --print-task-id'; else printf '%s\n' add >> "$base/submissions"; printf '%s\n' 7; fi ;;
 enqueue) [ "${4-}" != --help ] || printf '%s\n' 'Usage: pueue enqueue <TASK_IDS>...' ;;
 *) exit 64 ;;
esac
`
