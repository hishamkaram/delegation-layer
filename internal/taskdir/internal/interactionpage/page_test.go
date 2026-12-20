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
