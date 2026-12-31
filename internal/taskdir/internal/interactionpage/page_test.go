package interactionpage_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionpage"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/scenario"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestInteractionEventPagesDoNotSkipRecords(t *testing.T) {
	_, td := interactionfixture.Start(t, time.Until(scenario.Deadline(t)))
	for index := range 105 {
		message := taskinteraction.InteractionMessage{ID: fmt.Sprintf("%032x", index), Kind: "steer", Text: "bounded"}
		_, err := td.SubmitInteraction(message)
		testassert.Must(t, err)
	}
	first, cursor, err := td.InteractionEvents(0)
	testassert.Must(t, err)
	if len(first) != 100 || cursor != 100 {
		t.Fatalf("first page %d cursor %d", len(first), cursor)
	}
	second, next, err := td.InteractionEvents(cursor)
	testassert.Must(t, err)
	if len(second) != 6 || second[0].Sequence != 101 || next != 106 {
		t.Fatalf("second page %d cursor %d", len(second), next)
	}
	if _, _, err = td.InteractionEvents(next + 1); !errors.Is(err, taskinteraction.ErrInteractionRequest) {
		t.Fatalf("future cursor accepted: %v", err)
	}
}

func TestInteractionOversizedQuestionNeverEntersJournal(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	request := taskinteraction.InteractionRequest{ID: "large", TurnID: "turn-1", Questions: []taskinteraction.InteractionQuestion{{ID: "q", Text: strings.Repeat("x", 700*1024), FreeText: true}}}
	err := td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &request})
	if !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("unobservable question accepted: %v", err)
	}
	state, err := td.InteractionState()
	testassert.Must(t, err)
	if len(state.PendingRequests) != 0 || state.Cursor != 1 {
		t.Fatalf("rejected question persisted: %+v", state)
	}
	testassert.Must(t, td.SealInteraction())
}

// A provider may show any request within MaxQuestionBytes. The journal must take
// it when nothing else is open, or a question would fail the task.
func TestLargestShownQuestionFitsAnEmptyInteraction(t *testing.T) {
	questions := []taskinteraction.InteractionQuestion{{ID: "q", FreeText: true}}
	empty, err := controlrecord.MarshalCanonical(questions)
	testassert.Must(t, err)
	room := taskinteraction.MaxQuestionBytes - len(empty)
	for name, text := range map[string]string{"plain": strings.Repeat("x", room), "escaped": strings.Repeat("<", room/6)} {
		t.Run(name, func(t *testing.T) {
			_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
			questions[0].Text = text
			testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{
				ID: strings.Repeat("a", 32), TurnID: "turn-1", Questions: questions, Blocking: true, Dismissible: true,
			}}))
			testassert.Must(t, td.SealInteraction())
		})
	}
}

// Whatever the journal accepts must still be readable once the task ends with
// every question open and every message refused for the longest reason.
func TestLargestAcceptedInteractionCanStillBeRefusedAndClosed(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{
		ID: "large", TurnID: "turn-1", Questions: []taskinteraction.InteractionQuestion{{ID: "q", Text: strings.Repeat("x", 253*1024), FreeText: true}},
	}}))
	const attempts = 50
	var accepted []string
	for index := range attempts {
		message := taskinteraction.InteractionMessage{ID: fmt.Sprintf("%032x", index), Kind: "steer", Text: "x"}
		_, err := td.SubmitInteraction(message)
		if errors.Is(err, controlrecord.ErrControlRecordTooBig) {
			break
		}
		testassert.Must(t, err)
		accepted = append(accepted, message.ID)
	}
	if len(accepted) == 0 || len(accepted) == attempts {
		t.Fatalf("accepted %d messages; the limit was not reached", len(accepted))
	}
	for _, id := range accepted {
		testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "delivery", Delivery: &taskinteraction.InteractionDelivery{MessageID: id, State: "rejected", Reason: strings.Repeat("<", 4096)}}))
	}
	testassert.Must(t, td.SealInteraction())
	state, err := td.InteractionState()
	testassert.Must(t, err)
	if !state.Closed || len(state.UnansweredRequests) != 1 || len(state.Deliveries) != len(accepted) {
		t.Fatalf("closed=%t unanswered=%d deliveries=%d", state.Closed, len(state.UnansweredRequests), len(state.Deliveries))
	}
	for _, delivery := range state.Deliveries {
		if delivery.State != "rejected" || !strings.HasSuffix(delivery.Reason, "…") {
			t.Fatalf("delivery = %+v", delivery)
		}
	}
}

// The previous release's runner measures the open state after every delivery it
// writes. A message it could not follow with one would end its interaction.
func TestPreviousRunnerCanStillDeliverEveryAcceptedMessage(t *testing.T) {
	_, td := interactionfixture.StartPrevious(t, interactionfixture.DefaultBudget)
	testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{
		ID: "large", TurnID: "turn-1", Questions: []taskinteraction.InteractionQuestion{{ID: "q", Text: strings.Repeat("x", 253*1024), FreeText: true}},
	}}))
	const attempts = 50
	accepted := 0
	for ; accepted < attempts; accepted++ {
		_, err := td.SubmitInteraction(taskinteraction.InteractionMessage{ID: fmt.Sprintf("%032x", accepted), Kind: "steer", Text: "x"})
		if errors.Is(err, controlrecord.ErrControlRecordTooBig) {
			break
		}
		testassert.Must(t, err)
	}
	if accepted == 0 || accepted == attempts {
		t.Fatalf("accepted %d messages; the limit was not reached", accepted)
	}
	state, err := td.InteractionState()
	testassert.Must(t, err)
	for index := range state.Deliveries {
		state.Deliveries[index].State, state.Deliveries[index].Reason = "unknown", "delivery attempted; native acknowledgement pending"
	}
	data, err := controlrecord.MarshalCanonical(state)
	testassert.Must(t, err)
	if limit := controlrecord.MaxControlRecordSize / 4; len(data) > limit {
		t.Fatalf("its open state would take %d of %d bytes after %d deliveries", len(data), limit, accepted)
	}
}

// Closing adds a record, and so can add a digit to the cursor.
func TestFullestOpenInteractionStillFitsOnceItCloses(t *testing.T) {
	const lastSequence = 8192
	for _, cursor := range []uint64{1, 9, 99, 999} {
		state := taskinteraction.InteractionState{Capabilities: taskinteraction.InteractionCapabilities{Version: taskinteraction.CurrentVersion, Clarification: true}, TurnID: "turn-1", Cursor: cursor}
		for size := controlrecord.MaxControlRecordSize / 4; ; size-- {
			state.PendingRequests = []taskinteraction.InteractionRequest{{ID: "q", TurnID: "turn-1", Questions: []taskinteraction.InteractionQuestion{{ID: "q", Text: strings.Repeat("x", size), FreeText: true}}}}
			err := interactionpage.CheckSize(nil, state, lastSequence)
			if err == nil {
				break
			}
			if !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
				t.Fatal(err)
			}
		}
		testassert.Must(t, taskinteraction.ApplyInteractionEvent(&state, taskinteraction.InteractionEvent{Sequence: cursor + 1, Kind: "closed"}))
		if err := interactionpage.CheckSize(nil, state, lastSequence); err != nil {
			t.Fatalf("a full interaction at cursor %d cannot close: %v", cursor, err)
		}
	}
}
