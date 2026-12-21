package checkpoint

import (
	"context"
	"strings"
	"testing"
	"time"

	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

func TestCheckpointCanceledObserverKeepsOwnedRecoveryContext(t *testing.T) {
	store := checkpointtest.NewStore(t)
	operation := checkpointtest.OpenOrdinary(t, store, strings.Repeat("e", 32), time.Now().Add(-time.Second))
	deadline := operation.Deadline()
	observer, cancel := context.WithCancel(t.Context())
	cancel()
	description, err := ObserveCheckpoint(observer, store, wssubmission.OperationOptions{}, operation.Request().OperationID)
	if err != nil || description.ID != operation.Request().OperationID || description.State != checkpointcontract.CheckpointUnavailable {
		t.Fatalf("canceled observer canceled owned checkpoint recovery: %+v, %v", description, err)
	}
	if operation.Deadline() != deadline {
		t.Fatal("observation renewed the stored helper deadline")
	}
}
