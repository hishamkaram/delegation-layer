package interactionqueue_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func ask(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{
		ID: "question", TurnID: "turn-1", Blocking: true,
		Questions: []taskinteraction.InteractionQuestion{{ID: "color", Text: "Choose", Options: []string{"Blue", "Red"}}},
	}}))
}

func answer(id, color string) taskinteraction.InteractionMessage {
	return taskinteraction.InteractionMessage{ID: id, Kind: "reply", RequestID: "question", Answers: map[string][]string{"color": {color}}}
}

func requireWinner(t *testing.T, err error, want string) {
	t.Helper()
	var lost *taskinteraction.ReplyConflictError
	if !errors.As(err, &lost) || !errors.Is(err, taskinteraction.ErrInteractionConflict) || lost.WinnerMessageID != want || lost.RequestID != "question" {
		t.Fatalf("late answer = %v; want the winner %s", err, want)
	}
}

func TestRacingAnswersHaveOneWinnerThatEveryLoserIsTold(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	ask(t, td)
	const callers = 8
	results := make([]error, callers)
	done := make(chan struct{}, callers)
	start := make(chan struct{})
	for index := range callers {
		writer, err := store.OpenTask(td.TaskID)
		testassert.Must(t, err)
		t.Cleanup(func() { testassert.Must(t, writer.Close()) })
		go func() {
			<-start
			_, results[index] = writer.SubmitInteraction(answer(fmt.Sprintf("%032x", index+1), "Blue"))
			done <- struct{}{}
		}()
	}
	close(start)
	for range callers {
		<-done
	}
	winner := ""
	for index, err := range results {
		if err == nil {
			if winner != "" {
				t.Fatal("two answers won")
			}
			winner = fmt.Sprintf("%032x", index+1)
		}
	}
	if winner == "" {
		t.Fatalf("no answer won: %v", results)
	}
	for _, err := range results {
		if err != nil {
			requireWinner(t, err, winner)
		}
	}
}

func TestLateAnswerNamesTheWinnerAfterTheQuestionResolvedAndTheTaskEnded(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	ask(t, td)
	winner, late := strings.Repeat("a", 32), answer(strings.Repeat("b", 32), "Red")
	_, err := td.SubmitInteraction(answer(winner, "Blue"))
	testassert.Must(t, err)
	testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "resolved", RequestID: "question"}))
	_, err = td.SubmitInteraction(late)
	requireWinner(t, err, winner)
	testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "closed"}))
	_, err = td.SubmitInteraction(late)
	requireWinner(t, err, winner)
}

func TestAnswerToAQuestionAskedAgainIsNotLate(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	ask(t, td)
	_, err := td.SubmitInteraction(answer(strings.Repeat("a", 32), "Blue"))
	testassert.Must(t, err)
	testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "resolved", RequestID: "question"}))
	ask(t, td)
	second := strings.Repeat("b", 32)
	_, err = td.SubmitInteraction(answer(second, "Red"))
	testassert.Must(t, err)
	_, err = td.SubmitInteraction(answer(strings.Repeat("c", 32), "Blue"))
	requireWinner(t, err, second)
}

// A provider can withdraw a question and use its ID for another one while the
// reply to the first still waits. That reply must not answer the second.
func TestQueuedAnswerNeverReachesAQuestionAskedLater(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	ask(t, td)
	stale, fresh := strings.Repeat("a", 32), strings.Repeat("b", 32)
	_, err := td.SubmitInteraction(answer(stale, "Blue"))
	testassert.Must(t, err)
	testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "resolved", RequestID: "question"}))
	ask(t, td)
	next, err := td.NextInteraction()
	testassert.Must(t, err)
	if next != nil {
		t.Fatalf("the earlier answer was delivered to the later question: %+v", next)
	}
	receipt, err := td.SubmitInteraction(answer(stale, "Blue"))
	testassert.Must(t, err)
	if receipt.State != "rejected" || receipt.Reason == "" {
		t.Fatalf("earlier answer = %+v; want it rejected with a reason", receipt)
	}
	_, err = td.SubmitInteraction(answer(fresh, "Red"))
	testassert.Must(t, err)
	next, err = td.NextInteraction()
	testassert.Must(t, err)
	if next == nil || next.ID != fresh {
		t.Fatalf("delivered %+v; want the answer to the later question", next)
	}
}

var errBarrier = errors.New("injected directory barrier failure")

type refusedBarrier struct{ faultfixture.BaseFaultInjector }

func (*refusedBarrier) OnDirBarrier(string) error { return errBarrier }

func TestEarlierAnswerIsNotReportedBeforeItIsProvenDurable(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	ask(t, td)
	first := answer(strings.Repeat("a", 32), "Blue")
	_, err := td.SubmitInteraction(first)
	testassert.Must(t, err)
	store.SetFaultInjector(&refusedBarrier{})
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	for name, message := range map[string]taskinteraction.InteractionMessage{"repeat": first, "late": answer(strings.Repeat("b", 32), "Red")} {
		_, err = td.SubmitInteraction(message)
		if !errors.Is(err, errBarrier) || errors.Is(err, taskinteraction.ErrInteractionConflict) {
			t.Fatalf("%s answer = %v; want the barrier failure alone", name, err)
		}
	}
}
