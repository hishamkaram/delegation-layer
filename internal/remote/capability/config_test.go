package capability

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/connectorfeature"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
)

func TestPrepareUnlimitedRequiresAdvertisedSupport(t *testing.T) {
	config := taskrequest.TaskConfig{Budget: "unlimited"}
	if err := PrepareExecutionBudgetConfig(config, nil); !errors.Is(err, ErrCapabilityUnsupported) {
		t.Fatal(err)
	}
	if err := PrepareExecutionBudgetConfig(config, []string{connectorfeature.ExecutionBudgetFeature}); err != nil {
		t.Fatal(err)
	}
	if err := PrepareExecutionBudgetConfig(taskrequest.TaskConfig{Budget: "1m"}, nil); err != nil {
		t.Fatal(err)
	}
}
