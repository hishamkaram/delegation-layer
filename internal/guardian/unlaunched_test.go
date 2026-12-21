package guardian

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	guardianrecordfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/recordfixture"
	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/scopefixture"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func TestWorkspaceGuardianRejectsUnlaunchedFenceBeforePlanning(t *testing.T) {
	t.Run("fence only", func(t *testing.T) {
		assertWorkspaceFenceReplay(t, false)
	})
	t.Run("fence beside closed native lifetime", func(t *testing.T) {
		assertWorkspaceFenceReplay(t, true)
	})
}

func assertWorkspaceFenceReplay(t *testing.T, closedNative bool) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Errorf("close store: %v", closeErr)
		}
	})
	operationID := "abcdef0123456789abcdef0123456789"
	control, err := store.OpenWorkspaceOperation(t.Context(), operationID, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Errorf("close control: %v", closeErr)
		}
	})
	deadline := time.Now().Add(-time.Minute)
	operation, err := taskdir.NewControlLifetime(
		control,
		store.RootID,
		operationID,
		lifetimerecord.LifetimeOwnerWorkspace,
		taskdigest.ComputeSHA256([]byte("workspace-guardian-owner")),
		deadline,
	)
	if err != nil {
		t.Fatal(err)
	}
	if closedNative {
		putFenceBesideClosedLifetime(t, control, operation, deadline)
	} else if _, err = operation.SealLifetimeUnlaunchedContext(t.Context()); err != nil {
		t.Fatalf("seal workspace fence: %v", err)
	}

	guardian, planCalls, scopeCalls := newWorkspaceGuardianForUnlaunchedFence(t, store, operationID, operation, deadline)
	err = guardian.Run(t.Context())
	if *planCalls != 0 || *scopeCalls != 0 {
		t.Fatalf("workspace fence crossed planning boundary: plan=%d scope=%d", *planCalls, *scopeCalls)
	}
	assertWorkspaceFenceVerdict(t, closedNative, err)
}

func assertWorkspaceFenceVerdict(t *testing.T, closedNative bool, err error) {
	t.Helper()
	if closedNative {
		if !prooferr.DecisionIs(err, task.ErrEvidenceFault) || errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) || errors.Is(err, task.ErrTerminalTask) {
			t.Fatalf("contradictory workspace replay error = %v, want evidence fault without a closure verdict", err)
		}
	} else if !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("workspace guardian error = %v, want ErrLifetimeUnlaunched", err)
	}
}

func putFenceBesideClosedLifetime(t *testing.T, control *taskdir.ControlDir, operation *taskdir.ControlLifetime, deadline time.Time) {
	t.Helper()
	ctx := t.Context()
	owner, err := operation.AcquireLifetimeOwner(ctx)
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Errorf("release native owner: %v", releaseErr)
		}
	}()
	if err != nil {
		t.Fatal(err)
	}
	intent, err := operation.RecordLifetimeIntentContext(ctx, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "workspace-plan", BootID: "workspace-boot", Deadline: deadline,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = operation.RecordLifetimeRegistrationContext(ctx, lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: intent.ScopeKind, Assurance: intent.Assurance,
		ScopeID: "workspace-test-scope", BootID: intent.BootID, Deadline: deadline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = operation.RecordLifetimeWorkerWaitContext(ctx, lifetimefacts.LifetimeWorkerWaitFacts{Result: lifetimerecord.LifetimeWorkerWaitNotStarted}); err != nil {
		t.Fatal(err)
	}
	if _, err = operation.RecordLifetimeTerminationContext(ctx, lifetimerecord.LifetimeTerminationBudget); err != nil {
		t.Fatal(err)
	}
	durable, err := guardianclosure.ReadDurableClosureProof(ctx, operation)
	if err != nil {
		t.Fatalf("native lifetime must already be closed: %v", err)
	}
	if proof, proofErr := durable.Proof(); proofErr != nil || !proof.Closed() {
		t.Fatalf("native closure invalid: closed=%v err=%v", proof.Closed(), proofErr)
	}
	// Typed sealing refuses native records. Inject an individually valid
	// canonical fence into the same journal to exercise conflicting evidence.
	fence := lifetimerecord.LifetimeUnlaunchedRecord{
		SchemaVersion: task.SchemaVersion, RootID: intent.RootID, TaskID: intent.TaskID,
		OwnerKind: intent.OwnerKind, OwnerSHA256: intent.OwnerSHA256, Deadline: intent.Deadline,
		Cause: lifetimerecord.LifetimeUnlaunchedCauseDeadlineExpired, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	if err = lifetimerecord.ValidateLifetimeUnlaunchedRecord(&fence); err != nil {
		t.Fatal(err)
	}
	if created, putErr := control.PutContext(ctx, "lifetime-unlaunched.json", fence); putErr != nil || !created {
		t.Fatalf("inject contradictory fence: created=%v err=%v", created, putErr)
	}
}

func newWorkspaceGuardianForUnlaunchedFence(
	t *testing.T,
	store *taskdir.Store,
	operationID string,
	operation *taskdir.ControlLifetime,
	deadline time.Time,
) (*Guardian, *int, *int) {
	t.Helper()
	serverConn, clientConn := net.Pipe()
	t.Cleanup(func() {
		closeWorkspaceGuardianTestConnection(t, serverConn)
		closeWorkspaceGuardianTestConnection(t, clientConn)
	})
	ref, err := lifetime.NewRef(lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, "workspace-test-scope")
	if err != nil {
		t.Fatal(err)
	}
	scope := scopefixture.New(ref, nil)
	planCalls := 0
	scopeCalls := 0
	guardian, err := New(guardiansetup.Options{
		RootID:    store.RootID,
		TaskID:    operationID,
		OwnerKind: lifetimerecord.LifetimeOwnerWorkspace,
		Deadline:  deadline,
		Records:   operation,
		AcquireOwner: func(ctx context.Context) (guardiansetup.Owner, error) {
			return operation.AcquireLifetimeOwner(ctx)
		},
		ReconcileOwned: func(context.Context) error {
			t.Fatal("workspace fence attempted native recovery")
			return nil
		},
		Worker:     exec.Command("unused-workspace-worker"),
		Connection: serverConn,
		PlanFactory: func(string, string, string) (lifetimeplan.Plan, error) {
			planCalls++
			return lifetimeplan.NewPlan(lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, "workspace-plan")
		},
		ScopeFactory: func(lifetimeplan.Plan) (guardiansetup.Scope, error) {
			scopeCalls++
			return scope, nil
		},
		Now: func() time.Time { return deadline.Add(-time.Minute) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return guardian, &planCalls, &scopeCalls
}

func closeWorkspaceGuardianTestConnection(t *testing.T, connection net.Conn) {
	t.Helper()
	if err := connection.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		t.Errorf("close workspace guardian test connection: %v", err)
	}
}

type lifetimeGuardianRecordsWithoutUnlaunched struct{ guardiansetup.Records }

func TestWorkspaceGuardianRequiresTypedUnlaunchedReader(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	t.Cleanup(func() {
		if err := serverConn.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			t.Errorf("close server connection: %v", err)
		}
		if err := clientConn.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			t.Errorf("close client connection: %v", err)
		}
	})
	records := guardianrecordfixture.New(guardianrecordfixture.Script{OwnerKind: lifetimerecord.LifetimeOwnerWorkspace})
	guardian := &Guardian{options: guardiansetup.Options{
		OwnerKind: lifetimerecord.LifetimeOwnerWorkspace,
		Records:   lifetimeGuardianRecordsWithoutUnlaunched{Records: records},
	}}
	if err := guardian.replay().BeforeLaunch(t.Context()); !errors.Is(err, guardiansetup.ErrInvalid) {
		t.Fatalf("workspace records without fence reader = %v, want invalid guardian configuration", err)
	}
}
