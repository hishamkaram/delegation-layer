package testsupport

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/guardian"
	guardianlaunchgate "github.com/hishamkaram/delegation-layer/internal/guardian/launchgate"
	guardianlaunchproject "github.com/hishamkaram/delegation-layer/internal/guardian/launchproject"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	guardianworkerclient "github.com/hishamkaram/delegation-layer/internal/guardian/workerclient"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func (f *RecordFixture) CloseTask(t *testing.T) {
	t.Helper()
	if err := f.CloseTaskResult(t); err != nil {
		t.Fatalf("close: %v", err)
	}
}

// CloseTaskResult returns the guardian's close reply for callers that expect
// the termination transition to refuse acknowledgement.
func (f *RecordFixture) CloseTaskResult(t *testing.T) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	return f.client.CloseTask(ctx)
}

func (f *RecordFixture) Hello(t *testing.T) {
	t.Helper()
	client, err := guardianworkerclient.NewWorkerClient(f.connection, productionRecordGuardianScope{}, f.taskID, f.deadline,
		func(*exec.Cmd, *guardianlaunchproject.ProjectDirectory) (guardianlaunchgate.LaunchGate, error) {
			return productionRecordGuardianGate{}, nil
		})
	if err != nil {
		t.Fatalf("hello: %v", err)
	}
	f.client = client
}

func (f *RecordFixture) RunCommand(t *testing.T) {
	t.Helper()
	command := exec.Command("unused-lifetime-provider")
	if err := f.client.StartCommand(command, func() error {
		command.Process = &os.Process{Pid: 101}
		return nil
	}); err != nil {
		t.Fatalf("start: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err := f.client.FinishCommand(ctx, command); err != nil {
		t.Fatalf("finish: %v", err)
	}
}

func (f *RecordFixture) WaitRun(t *testing.T) error {
	t.Helper()
	select {
	case err := <-f.runDone:
		return err
	case <-time.After(hanglimit.Duration):
		t.Fatal("production record guardian did not finish")
		return nil
	}
}

func (w *productionRecordGuardianWorker) release() {
	w.once.Do(func() { close(w.done) })
}

func (w *productionRecordGuardianWorker) setWaitError(err error) {
	w.mu.Lock()
	w.waitErr = err
	w.mu.Unlock()
}

const recordWorkerPID = 303

func (w *productionRecordGuardianWorker) start(cmd *exec.Cmd) error {
	cmd.Process = &os.Process{Pid: recordWorkerPID}
	return nil
}

// abort and killUnwaited end the fake worker. The fixture's PID is fabricated,
// so the production signal paths must never see it.
func (w *productionRecordGuardianWorker) abort(context.Context, processidentity.ProcessRef) error {
	w.release()
	return nil
}

func (w *productionRecordGuardianWorker) killUnwaited(*exec.Cmd) error {
	w.release()
	return nil
}

func (w *productionRecordGuardianWorker) wait(*exec.Cmd) error {
	<-w.done
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.waitErr
}

// The worker only exists in this fixture. Its exit is never a host PID lookup.
func (w *productionRecordGuardianWorker) awaitExit(ctx context.Context, pid int) error {
	if pid != recordWorkerPID {
		return guardiansetup.ErrInvalid
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-w.done:
		return nil
	}
}

const TaskID = "0123456789abcdef0123456789abcdef"

func NewRecordFixture(
	t *testing.T,
	rootID, taskID, ownerKind string,
	deadline time.Time,
	records guardiansetup.Records,
	acquireOwner func(context.Context) (guardiansetup.Owner, error),
	configure func(*guardiansetup.Options),
) *RecordFixture {
	t.Helper()
	parent, child := net.Pipe()
	worker := &productionRecordGuardianWorker{done: make(chan struct{})}
	options := productionRecordGuardianOptions(t, parent, worker)
	options.RootID, options.TaskID, options.OwnerKind = rootID, taskID, ownerKind
	options.Deadline, options.Records, options.AcquireOwner = deadline, records, acquireOwner
	if configure != nil {
		configure(&options)
	}
	owner, err := guardian.New(options)
	if err != nil {
		t.Fatal(errors.Join(err, parent.Close(), child.Close()))
	}
	done, exited := make(chan error, 1), make(chan struct{})
	fixture := &RecordFixture{
		connection: child, worker: worker, taskID: taskID, deadline: deadline,
		runDone: done,
	}
	go func() {
		done <- owner.Run(t.Context())
		close(exited)
	}()
	t.Cleanup(func() {
		worker.release()
		if fixture.client != nil {
			if err := fixture.client.Close(); err != nil {
				t.Errorf("close production record worker client: %v", err)
			}
		}
		CloseConnection(t, child)
		CloseConnection(t, parent)
		select {
		case <-exited:
		case <-time.After(hanglimit.Duration):
			t.Error("production record guardian did not finish cleanup")
			// Store cleanup must not race an owner that is still finalizing.
			<-exited
		}
	})
	return fixture
}

type RecordFixture struct {
	client     *guardianworkerclient.WorkerClient
	connection net.Conn
	worker     *productionRecordGuardianWorker
	taskID     string
	deadline   time.Time
	runDone    <-chan error
}

type productionRecordGuardianGate struct{}

func (productionRecordGuardianGate) Abort() error { return nil }

func (productionRecordGuardianGate) Release() error { return nil }

func (productionRecordGuardianGate) Started(error) error { return nil }

func productionRecordGuardianOptions(t *testing.T, connection net.Conn, worker *productionRecordGuardianWorker) guardiansetup.Options {
	t.Helper()
	ref, err := lifetime.NewRef(lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, "test-scope")
	if err != nil {
		t.Fatal(err)
	}
	return guardiansetup.Options{
		Connection: connection,
		Worker:     exec.Command("unused-lifetime-worker"),
		PlanFactory: func(string, string, string) (lifetimeplan.Plan, error) {
			return lifetimeplan.NewPlan(lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, "pg:00000000000000000000000000000000")
		},
		ScopeFactory: func(lifetimeplan.Plan) (guardiansetup.Scope, error) {
			return productionRecordGuardianScope{ref: ref}, nil
		},
		BootID:               func() (string, error) { return "test-boot", nil },
		StartWorker:          worker.start,
		WaitWorker:           worker.wait,
		AbortWorker:          worker.abort,
		KillUnwaitedWorker:   worker.killUnwaited,
		AwaitWorkerPIDVacant: worker.awaitExit,
		AwaitWorkerAbsent: func(ctx context.Context, ref processidentity.ProcessRef) error {
			return worker.awaitExit(ctx, ref.PID())
		},
		ObserveWorker: func(*exec.Cmd) (processidentity.ProcessRef, error) {
			return processidentity.NewProcessRef(recordWorkerPID, "worker-start-token")
		},
		ReconcileOwned:      func(context.Context) error { return nil },
		WaitRecordRetry:     func(context.Context) error { return nil },
		FinalizationBackoff: func(context.Context, time.Duration) error { return nil },
		CleanupTimeout:      time.Second,
	}
}

type productionRecordGuardianScope struct{ ref lifetime.Ref }

func (productionRecordGuardianScope) BindOwnerProcess() error { return nil }

func (productionRecordGuardianScope) Configure(*exec.Cmd) error { return nil }

func (productionRecordGuardianScope) DestroyEmpty() error { return nil }

func (productionRecordGuardianScope) EmptyContext(context.Context, []launchidentity.LaunchRef) (bool, error) {
	return true, nil
}

func (productionRecordGuardianScope) ObserveStarted(pid int) (launchidentity.LaunchRef, error) {
	return launchidentity.NewLaunchRef(pid, "test-start", pid)
}

func (productionRecordGuardianScope) PendingStartEmptyContext(context.Context) (bool, error) {
	return true, nil
}

func (s productionRecordGuardianScope) Reference() lifetime.Ref { return s.ref }

func (productionRecordGuardianScope) Release() error { return nil }

func (productionRecordGuardianScope) Terminate(context.Context, []launchidentity.LaunchRef) error {
	return nil
}

func (productionRecordGuardianScope) TrackOwnerProcess(processidentity.ProcessRef) error { return nil }

type productionRecordGuardianWorker struct {
	done    chan struct{}
	once    sync.Once
	mu      sync.Mutex
	waitErr error
}

func CloseConnection(t *testing.T, conn net.Conn) {
	t.Helper()
	if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		t.Errorf("close parent connection: %v", err)
	}
}

func (f *RecordFixture) ReleaseWorker() { f.worker.release() }

func (f *RecordFixture) SetWorkerWaitError(err error) { f.worker.setWaitError(err) }
