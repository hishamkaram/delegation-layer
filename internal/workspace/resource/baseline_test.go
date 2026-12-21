package resource

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/baselinekey"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

func TestTurnBaselineInventoryRejectsMalformedFamilyName(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, EstablishResource)
	defer journalfixture.Close(t, resource)
	if err := resource.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, err := tx.Put(baselinekey.Prefix+"1.json", capturecontract.TurnBaseline{})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := resource.TurnBaselines(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("malformed baseline name error=%v, want evidence fault", err)
	}
}
