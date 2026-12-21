package waitinventory

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestWaitInventoryRejectsMissingIntent(t *testing.T) {
	if err := Validate([]string{recordpath.IntentName(1), recordpath.IntentName(3)}, 3); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("gapped inventory accepted: %v", err)
	}
}
