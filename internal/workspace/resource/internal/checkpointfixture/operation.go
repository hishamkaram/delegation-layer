package checkpointfixture

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	wsoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

func Open(t *testing.T, store *taskdir.Store, request contract.OperationRequest) *wsoperation.Operation {
	t.Helper()
	operation, err := wsoperation.OpenOperation(t.Context(), store, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := operation.Close(); err != nil {
			t.Error(err)
		}
	})
	return operation
}
