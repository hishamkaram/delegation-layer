package checkpointtest

import (
	"testing"
	"time"

	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	checkpointfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/checkpoint"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

type Reserved struct {
	Recovery    *recoveryfixture.RecoveryFixture
	Operation   *workspaceoperation.Operation
	Target      checkpointcontract.CheckpointTarget
	Reservation usecontract.Reservation
}

// NewReserved models a managed creation whose reservation
// committed but whose resource reference was lost before RecordOperation.
func NewReserved(t *testing.T) Reserved {
	t.Helper()
	return NewReservedIn(t, recoveryfixture.NewRecoveryFixture(t))
}

// ReservedID names the creation of a reserved managed checkpoint.
const ReservedID = "11111111111111111111111111111111"

// NewReservedIn is NewReserved over recovery.
func NewReservedIn(t *testing.T, recovery *recoveryfixture.RecoveryFixture) Reserved {
	t.Helper()
	source, checkout := checkpointfixture.ManagedCheckpointFixture(t, recovery.Resource)
	selection := workspace.CheckpointSelection{Kind: workspace.CheckpointManaged}
	operation := OpenCreation(t, recovery.Store, ReservedID, recovery.Resource.Request().WorkspaceID, selection, time.Now().Add(time.Hour))
	use := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: operation.Request().OperationID, SHA256: operation.Digest()}
	reservation, err := recovery.Resource.Reserve(t.Context(), use)
	if err != nil {
		t.Fatal(err)
	}
	target := checkpointcontract.CheckpointTarget{Source: source, CheckoutRoot: checkout.CheckoutPath, AdminDir: checkout.AdminDir}
	return Reserved{Recovery: recovery, Operation: operation, Target: target, Reservation: reservation}
}
