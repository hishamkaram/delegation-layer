package successorrequest

import (
	"testing"

	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
)

// The successor is dispatched next. If its mode still counted as omitted, that
// dispatch would replace the inherited mode with the provider's default.
func TestContinuationSettlesTheInheritedMode(t *testing.T) {
	for _, inherited := range []bool{false, true} {
		predecessor := &taskspec.TaskRecord{RequestedConfig: taskrequest.TaskConfig{Permission: "read-only", Interactive: inherited}}
		request := dispatchrequest.DispatchRequest{InteractionOmitted: true, Config: taskrequest.TaskConfig{Budget: "1m"}}
		successor, err := BuildContinuationRequest(request, t.TempDir(), predecessor, nil, []byte("brief"))
		if err != nil {
			t.Fatal(err)
		}
		if successor.InteractionOmitted || successor.Config.Interactive != inherited {
			t.Fatalf("inherited interactive=%t became interactive=%t omitted=%t", inherited, successor.Config.Interactive, successor.InteractionOmitted)
		}
	}
}
