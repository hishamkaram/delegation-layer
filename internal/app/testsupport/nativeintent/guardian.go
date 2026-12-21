package nativeintent

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"runtime"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootproof"
	"github.com/hishamkaram/delegation-layer/internal/guardian"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

const nativeIntentGuardianLimit = time.Minute

var (
	ErrScope                 = errors.New("native intent scope factory sentinel")
	errNativeIntentWorkerRan = errors.New("native intent worker start must not run")
)

// Guardian runs one production guardian whose scope factory
// fails after the intent is durable, before creating a native scope. Worker
// start remains a tripwire.
func Guardian(t *testing.T, td *taskdir.TaskDir, rootID, taskID, runner string) (error, bool) {
	t.Helper()
	connection, peer := net.Pipe()
	t.Cleanup(func() {
		if err := errors.Join(connection.Close(), peer.Close()); err != nil {
			t.Errorf("close guardian control pipe: %v", err)
		}
	})
	scopeAttempted := false
	owner, err := guardian.New(guardiansetup.Options{
		RootID:   rootID,
		TaskID:   taskID,
		Deadline: time.Now().Add(time.Hour),
		Records:  td,
		AcquireOwner: func(ctx context.Context) (guardiansetup.Owner, error) {
			return td.AcquireLifetimeOwner(ctx)
		},
		ReconcileOwned: func(ctx context.Context) error {
			return guardianrecovery.ReconcileTaskLifetimeOwned(ctx, td)
		},
		Worker:     exec.Command(runner),
		Connection: connection,
		ScopeFactory: func(lifetimeplan.Plan) (guardiansetup.Scope, error) {
			scopeAttempted = true
			if intent, readErr := td.ReadLifetimeIntentContext(t.Context()); readErr != nil || intent == nil {
				t.Errorf("scope attempted before durable intent: %+v err=%v", intent, readErr)
			}
			return nil, ErrScope
		},
		StartWorker: func(*exec.Cmd) error {
			t.Error(errNativeIntentWorkerRan)
			return errNativeIntentWorkerRan
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), nativeIntentGuardianLimit)
	defer cancel()
	return owner.Run(ctx), scopeAttempted
}

// RequireOnly proves the guardian left exactly its actual native
// intent: the real Prepare plan and boot identity, and nothing after it.
func RequireOnly(t *testing.T, td *taskdir.TaskDir, rootID, taskID string) *lifetimerecord.LifetimeIntentRecord {
	t.Helper()
	evidence, err := lifetimeread.LoadEvidence(t.Context(), td)
	if err != nil {
		t.Fatal(err)
	}
	intent := evidence.Intent
	if intent == nil || evidence.Registration != nil || evidence.Worker != nil || evidence.WorkerWait != nil || len(evidence.Launches) != 0 || evidence.Termination != nil {
		t.Fatalf("guardian lifetime evidence = %+v, want intent only", evidence)
	}
	plan, err := lifetime.Prepare(rootID, lifetimerecord.LifetimeOwnerTask, taskID)
	if err != nil {
		t.Fatal(err)
	}
	bootID, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	if intent.ScopeKind != string(plan.Kind()) || intent.Assurance != string(plan.Assurance()) || intent.ScopePlan != plan.Identifier() || intent.BootID != bootID {
		t.Fatalf("intent = %+v, want actual plan %s/%s %q on boot %q", intent, plan.Kind(), plan.Assurance(), plan.Identifier(), bootID)
	}
	t.Logf("native lifetime backend: goos=%s kind=%s assurance=%s; %s", runtime.GOOS, intent.ScopeKind, intent.Assurance, nativeIntentRecoveryPath(plan.Kind()))
	rebootproof.RequireUnpublished(t, td)
	return intent
}

// nativeIntentRecoveryPath names what recovery inspects for the selected plan.
func nativeIntentRecoveryPath(kind lifetimebackend.Kind) string {
	if kind == lifetimebackend.KindCgroupV2 {
		return "recovery reopens the exact planned cgroup location"
	}
	return "an unregistered process-group plan has no prelaunch resource, so recovery reports it absent"
}

// RequireRecovered proves recovery published only the canonical
// absent-worker witness beside the unchanged intent.
func RequireRecovered(t *testing.T, td *taskdir.TaskDir, intent *lifetimerecord.LifetimeIntentRecord) {
	t.Helper()
	evidence, err := lifetimeread.LoadEvidence(t.Context(), td)
	if err != nil {
		t.Fatal(err)
	}
	if evidence.Intent == nil || *evidence.Intent != *intent || evidence.Registration != nil || evidence.Worker != nil || len(evidence.Launches) != 0 || evidence.Termination != nil {
		t.Fatalf("recovered lifetime evidence = %+v, want unchanged intent without fabricated records", evidence)
	}
	requireNativeIntentAbsenceWitness(t, td, evidence.WorkerWait)
}

// requireNativeIntentAbsenceWitness requires the unregistered-disposed worker
// absence and the canonical closure proof it completes.
func requireNativeIntentAbsenceWitness(t *testing.T, td *taskdir.TaskDir, wait *lifetimerecord.LifetimeWorkerWaitRecord) {
	t.Helper()
	if wait == nil || wait.Result != lifetimerecord.LifetimeWorkerWaitAbsent || wait.AbsenceProof != lifetimerecord.LifetimeAbsenceUnregisteredDisposed || wait.ExitCode != nil || wait.ChildPID != 0 {
		t.Fatalf("worker witness = %+v, want unregistered-disposed absence", wait)
	}
	proof, err := guardianclosure.ReadClosureProof(t.Context(), td)
	if err != nil || !proof.Closed() || proof.Kind() != lifetimeclosure.LifetimeClosureUnregisteredRecovered || proof.TerminationSHA256() != "" || proof.WorkerWaitSHA256() == "" {
		t.Fatalf("closure proof = %+v err=%v, want closed unregistered-recovered", proof, err)
	}
}
