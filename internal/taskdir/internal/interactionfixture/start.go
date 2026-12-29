package interactionfixture

import (
	"testing"
	"time"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

// DefaultBudget is the product budget of an ordinary interactive
// fixture task; scenarios that outlast it must ask for a longer one.
const DefaultBudget = time.Minute

// Start runs an interactive task under this release's runner.
func Start(t *testing.T, budget time.Duration) (*taskdir.Store, *taskdir.TaskDir) {
	t.Helper()
	return start(t, budget, taskinteraction.CurrentVersion)
}

// StartPrevious runs one under the previous release's runner, whose ready event
// names no journal version.
func StartPrevious(t *testing.T, budget time.Duration) (*taskdir.Store, *taskdir.TaskDir) {
	t.Helper()
	return start(t, budget, 0)
}

// start derives the interaction deadline from the task
// budget (StartedAt + BudgetNanos), so the request and both requested
// configurations carry the same whole-second normalized budget.
func start(t *testing.T, budget time.Duration, version int) (*taskdir.Store, *taskdir.TaskDir) {
	t.Helper()
	budget = budget.Truncate(time.Second)
	if budget <= 0 {
		t.Fatalf("interactive budget %s must be at least one second", budget)
	}
	s := storefixture.Open(t, taskdir.InitStore)
	req, meta, brief := taskfixture.Input(t, s.RootID)
	req.BudgetNanos = int64(budget)
	req.RequestedConfig.Budget = budget.String()
	req.RequestedConfig.Interactive = true
	meta.RequestedConfig = req.RequestedConfig
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	permit := executionfixture.Consume(t, td.PrepareStart)
	t.Cleanup(func() { testassert.Must(t, permit.Release()) })
	testassert.Must(t, td.RecordStarted(0))
	testassert.Must(t, td.BeginInteraction())
	testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "ready", TurnID: "turn-1", Capabilities: &taskinteraction.InteractionCapabilities{Version: version, Steering: true, Clarification: true}}))
	return s, td
}
