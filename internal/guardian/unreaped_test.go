package guardian

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	guardiancontainment "github.com/hishamkaram/delegation-layer/internal/guardian/containment"
	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/workerfixture"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// The worker cannot be identified, its one pre-Wait kill is refused, and
// Wait returns no status. Only the later vacancy observation can allow closure.
func TestGuardianUnobservedFailedWaitCannotReleaseCustody(t *testing.T) {
	var operation *taskdir.ControlLifetime
	observation := errors.New("worker identity unavailable")
	refusal := os.NewSyscallError("kill", syscall.EPERM)
	prereap := os.NewSyscallError("waitid", syscall.EACCES)
	checking, vacant := make(chan struct{}), make(chan struct{})
	var calls []string
	attempts := 0
	deadline := lifetimeGuardianScenarioDeadline(t, lifetimeGuardianScenarioBudget)
	f := newLifetimeGuardianTestFixtureWithOptionsAndContext(t, t.Context(), deadline, nil,
		lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, nil, nil,
		func(o *guardiansetup.Options) {
			o.Now = time.Now
			o.Deadline = deadline
			o.CleanupTimeout = guardiancontainment.DefaultCleanupTimeout
			operation = newGuardianCapacityControlLifetime(t, o)
			o.ObserveWorker = func(*exec.Cmd) (processidentity.ProcessRef, error) {
				calls = append(calls, "observe")
				return processidentity.ProcessRef{}, observation
			}
			o.KillUnwaitedWorker = func(*exec.Cmd) error {
				calls = append(calls, "unwaited kill")
				return refusal
			}
			o.WaitWorker = func(*exec.Cmd) error {
				calls = append(calls, "wait")
				return prereap
			}
			o.AwaitWorkerPIDVacant = func(ctx context.Context, pid int) error {
				attempts++
				if pid != workerfixture.PID {
					t.Errorf("vacancy checked for PID %d, want the started worker", pid)
				}
				if attempts == 1 {
					return syscall.EPERM
				}
				if attempts == 2 {
					close(checking)
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-vacant:
					return nil
				}
			}
		})
	// On assertion failure let the guardian finish before its fixture joins it.
	release := sync.OnceFunc(func() { close(vacant) })
	t.Cleanup(release)
	select {
	case <-checking:
		requireUnreapedWorkerRetained(t, f, operation)
	case err := <-f.runDone:
		t.Fatalf("guardian released custody without worker exit evidence: %v", err)
	case <-time.After(hanglimit.Duration):
		t.Fatal("guardian did not retry denied vacancy proof")
	}
	release()
	runErr := f.waitRun(t)
	if !errors.Is(runErr, observation) || !errors.Is(runErr, refusal) || !errors.Is(runErr, prereap) {
		t.Fatalf("lost startup or Wait failure: %v", runErr)
	}
	if !slices.Equal(calls, []string{"observe", "unwaited kill", "wait"}) || attempts != 2 {
		t.Fatalf("startup ports %v, vacancy attempts %d", calls, attempts)
	}
	requireUnreapedWorkerSettled(t, f, operation)
}

func requireUnreapedWorkerRetained(t *testing.T, f *lifetimeGuardianTestFixture, operation *taskdir.ControlLifetime) {
	t.Helper()
	if _, err := operation.ReadLifetimeWorkerWaitContext(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("worker Wait before vacancy proof: %v", err)
	}
	if _, err := operation.ReadLifetimeTerminationContext(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("termination before vacancy proof: %v", err)
	}
	if _, err := guardianclosure.ReadDurableClosureProof(t.Context(), operation); !guardianclosure.ProofPendingOnly(err) {
		t.Fatalf("closure before vacancy proof: %v", err)
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 0 || release != 0 {
		t.Fatalf("unproven exit disposed scope: destroy=%d release=%d", destroy, release)
	}
	if lease, ok := f.guardian.owner.(*taskdir.LifetimeOwnerLease); !ok || !lease.CleanupPending() {
		t.Fatal("lifetime owner released before vacancy proof")
	}
}

func requireUnboundWaitClosure(t *testing.T, operation *taskdir.ControlLifetime) {
	t.Helper()
	wait, err := operation.ReadLifetimeWorkerWaitContext(t.Context())
	if err != nil || !lifetimerecord.LifetimeWorkerWaitIsUnbound(wait) || wait.ChildPID != workerfixture.PID ||
		wait.Result != lifetimerecord.LifetimeWorkerWaitError || wait.ExitCode != nil {
		t.Fatalf("unbound Wait = %+v, err=%v", wait, err)
	}
	durable, err := guardianclosure.ReadDurableClosureProof(t.Context(), operation)
	if err != nil {
		t.Fatal(err)
	}
	if proof, proofErr := durable.Proof(); proofErr != nil || proof.Kind() != lifetimeclosure.LifetimeClosureRegisteredNative {
		t.Fatalf("closure after proof: kind=%v err=%v", proof.Kind(), proofErr)
	}
}

func requireUnreapedWorkerSettled(t *testing.T, f *lifetimeGuardianTestFixture, operation *taskdir.ControlLifetime) {
	t.Helper()
	if aborts, _ := f.worker.Aborts(); len(aborts) != 0 || f.worker.AbsenceCalls() != 0 || f.guardian.helloReceived {
		t.Fatal("unobserved worker received hello or an identity-based operation")
	}
	requireUnboundWaitClosure(t, operation)
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("final scope disposal: destroy=%d release=%d", destroy, release)
	}
	ctx, cancel := context.WithTimeout(t.Context(), guardiancontainment.DefaultCleanupTimeout)
	defer cancel()
	lease, err := ownerlease.Acquire(ctx, t, operation.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	if err = lease.Release(); err != nil {
		t.Fatal(err)
	}
}
