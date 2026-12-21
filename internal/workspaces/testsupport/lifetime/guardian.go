package lifetime

import (
	"context"
	"testing"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	guardianfixture "github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

func GuardianWithRealRecords(t *testing.T, store *taskdir.Store, operation *workspaceoperation.Operation) *guardianfixture.RecordFixture {
	t.Helper()
	return guardianfixture.NewRecordFixture(t, store.RootID, operation.Request().OperationID,
		lifetimerecord.LifetimeOwnerWorkspace, operation.Deadline(), operation,
		func(ctx context.Context) (guardiansetup.Owner, error) { return operation.AcquireLifetimeOwner(ctx) },
		func(options *guardiansetup.Options) {
			options.ReconcileOwned = func(ctx context.Context) error { return guardianrecovery.ReconcileRecordsOwned(ctx, operation) }
		})
}

func SeedRealOperationClosure(t *testing.T, store *taskdir.Store, operation *workspaceoperation.Operation, readClosure func(context.Context, *workspaceoperation.Operation) (guardianclosure.ClosureProof, error)) guardianclosure.ClosureProof {
	t.Helper()
	fixture := GuardianWithRealRecords(t, store, operation)
	fixture.Hello(t)
	fixture.RunCommand(t)
	fixture.CloseTask(t)
	fixture.ReleaseWorker()
	if err := fixture.WaitRun(t); err != nil {
		t.Fatal(err)
	}
	proof, err := readClosure(t.Context(), operation)
	if err != nil {
		t.Fatal(err)
	}
	if proof.TerminationSHA256() == "" || proof.WorkerWaitSHA256() == "" {
		t.Fatal("real guardian fixture did not publish exact termination and worker-wait proofs")
	}
	return proof
}
