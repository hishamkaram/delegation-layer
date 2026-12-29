package interactiondeadline_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionjournal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func expireDeadline(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	path := filepath.Join(td.Dir, "interaction", "00000000000000000001.json")
	data, err := os.ReadFile(path)
	testassert.Must(t, err)
	var record interactionjournal.Record
	testassert.Must(t, controlrecord.DecodeStrict(data, &record))
	record.Event.Deadline = "2000-01-01T00:00:00Z"
	data, err = controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(path, data, 0o600))
}

func TestInteractionDeadlineClosesObservationAndSubmission(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	expireDeadline(t, td)
	state, err := td.InteractionState()
	testassert.Must(t, err)
	if !state.Closed || len(state.PendingRequests) != 0 {
		t.Fatalf("expired channel still open: %+v", state)
	}
	if _, err = td.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("c", 32), Kind: "steer", Text: "late"}); !errors.Is(err, taskinteraction.ErrInteractionClosed) {
		t.Fatalf("expired submission: %v", err)
	}
}

// No runner writes a closed event here: only the deadline proves the end. The
// previous release's tasks keep the output they had.
func TestExpiredTaskNamesItsUnansweredQuestion(t *testing.T) {
	for _, test := range []struct {
		name  string
		start func(*testing.T, time.Duration) (*taskdir.Store, *taskdir.TaskDir)
		want  string
	}{
		{name: "this release", start: interactionfixture.Start, want: `"pending_requests":[],"unanswered_requests":[{"id":"question"`},
		{name: "previous release", start: interactionfixture.StartPrevious, want: `"pending_requests":null,"deliveries":[{"message_id":"` + strings.Repeat("a", 32) + `","state":"queued"}]`},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, td := test.start(t, interactionfixture.DefaultBudget)
			testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{ID: "question", TurnID: "turn-1", Questions: []taskinteraction.InteractionQuestion{{ID: "q", Text: "Which?", FreeText: true}}}}))
			_, err := td.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "guidance"})
			testassert.Must(t, err)
			expireDeadline(t, td)
			state, err := td.InteractionState()
			testassert.Must(t, err)
			data, err := controlrecord.MarshalCanonical(state)
			testassert.Must(t, err)
			if !state.Closed || !strings.Contains(string(data), test.want) {
				t.Fatalf("expired state = %s; want %s", data, test.want)
			}
		})
	}
}

// The interaction deadline is provider StartedAt + the task budget, so a task
// that started two minutes ago is expired under the default budget and still
// open under a longer one.
func TestInteractiveTaskBudgetGovernsInteractionDeadline(t *testing.T) {
	for _, test := range []struct {
		name   string
		budget time.Duration
		open   bool
	}{
		{name: "default budget expired", budget: interactionfixture.DefaultBudget, open: false},
		{name: "long budget open", budget: time.Hour, open: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, td := interactionfixture.Start(t, test.budget)
			path := filepath.Join(td.Dir, "provider.started.json")
			var started startedrecord.ProviderStartedRecord
			data, err := os.ReadFile(path)
			testassert.Must(t, err)
			testassert.Must(t, controlrecord.DecodeStrict(data, &started))
			started.StartedAt = time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339Nano)
			data, err = controlrecord.MarshalCanonical(started)
			testassert.Must(t, err)
			testassert.Must(t, os.WriteFile(path, data, 0o600))
			_, err = td.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("e", 32), Kind: "steer", Text: "budgeted"})
			if test.open {
				testassert.Must(t, err)
			} else if !errors.Is(err, taskinteraction.ErrInteractionClosed) {
				t.Fatalf("submission after the default budget: %v", err)
			}
		})
	}
}
