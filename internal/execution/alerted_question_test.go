package execution

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/tracefixture"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

type askedAlert struct {
	id       string
	saved    bool
	deadline time.Time
}

// recordingAlerts notes whether the question was already saved when asked.
type recordingAlerts struct {
	td     *taskdir.TaskDir
	events *tracefixture.Log
	asked  chan askedAlert
}

func (a recordingAlerts) Begin() { a.events.Add("alerts-begin") }
func (a recordingAlerts) Stop()  { a.events.Add("alerts-stop") }
func (a recordingAlerts) Asked(request taskinteraction.InteractionRequest, deadline time.Time) {
	state, err := a.td.InteractionState()
	saved := err == nil && len(state.PendingRequests) == 1 && state.PendingRequests[0].ID == request.ID
	a.asked <- askedAlert{id: request.ID, saved: saved, deadline: deadline}
}

func TestQuestionIsAlertedAfterItIsSaved(t *testing.T) {
	_, engine := preparedInteraction(t)
	alerts := recordingAlerts{td: engine.td, events: &tracefixture.Log{}, asked: make(chan askedAlert, 1)}
	engine.alerts = alerts
	budget, _ := armBudget(expiry.RealClock{}, time.Minute, Options{})
	engine.start(budget, clockfixture.NewManual(), nil)
	engine.Observe([]byte("ready\nask one\n"))
	select {
	case got := <-alerts.asked:
		if got.id != "one" || !got.saved || !got.deadline.Equal(budget.deadline) || got.deadline.IsZero() {
			t.Fatalf("alert = %+v; want the saved question and the deadline %s", got, budget.deadline)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("the question raised no alert")
	}
	tracefixture.Index(t, alerts.events.Snapshot(), "alerts-begin")
	engine.Observe([]byte("resolved one\ndone\n"))
	engine.endOutput(nil)
	runfixture.Require(t, engine.Complete())
	budget.complete(Options{})
	runfixture.Require(t, budget.await())
	if len(alerts.asked) != 0 {
		t.Fatal("one question raised a second alert")
	}
}

// The lifetime owner counts this runner's children, so no alert program may
// outlive the provider's turn.
func TestAlertsStopBeforeTheLifetimeIsProvenEmpty(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	events := &tracefixture.Log{}
	result := Run(td, permit, plan, Options{Lifetime: lifetimefixture.Recording{Events: events}, Alerts: recordingAlerts{td: td, events: events}})
	runfixture.AssertSuccess(t, result)
	tracefixture.Order(t, events.Snapshot(), "lifetime-start", "alerts-stop")
	tracefixture.Order(t, events.Snapshot(), "alerts-stop", "lifetime-finish")
}
