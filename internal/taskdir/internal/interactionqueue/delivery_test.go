package interactionqueue_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestInteractionInboxRetryNeverRedelivers(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	message := taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "Examine latency"}
	receipt, err := td.SubmitInteraction(message)
	testassert.Must(t, err)
	if receipt.State != "queued" {
		t.Fatalf("receipt: %+v", receipt)
	}
	next, err := td.NextInteraction()
	testassert.Must(t, err)
	if next == nil || next.ID != message.ID || next.TurnID != "turn-1" {
		t.Fatalf("wrong delivery: %+v", next)
	}
	// Simulate a crash at the ambiguity boundary: no sent or acknowledged record.
	observer, err := store.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, observer.Close()) })
	receipt, err = observer.SubmitInteraction(message)
	testassert.Must(t, err)
	if receipt.State != "unknown" {
		t.Fatalf("invented delivery certainty: %+v", receipt)
	}
	next, err = td.NextInteraction()
	testassert.Must(t, err)
	if next != nil {
		t.Fatal("ambiguous delivery replayed")
	}
	message.Text = "Changed payload"
	if _, err = observer.SubmitInteraction(message); !errors.Is(err, taskinteraction.ErrInteractionConflict) {
		t.Fatalf("changed replay: %v", err)
	}
}

func TestInteractionReservationRequiresRunnerOwnership(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	observer, err := store.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, observer.Close()) })
	if _, err = observer.NextInteraction(); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("observer got delivery authority: %v", err)
	}
}

func TestInteractionConcurrentRetryHasOneDurableMessage(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	message := taskinteraction.InteractionMessage{ID: strings.Repeat("d", 32), Kind: "steer", Text: "once"}
	const callers = 8
	ready := make(chan struct{}, callers)
	start := make(chan struct{})
	results := make(chan error, callers)
	for range callers {
		go func() {
			ready <- struct{}{}
			<-start
			_, err := td.SubmitInteraction(message)
			results <- err
		}()
	}
	for range callers {
		<-ready
	}
	close(start)
	// Join every submission before an assertion can release the fixture.
	var submissionErrors [callers]error
	for index := range submissionErrors {
		submissionErrors[index] = <-results
	}
	testassert.Must(t, errors.Join(submissionErrors[:]...))
	events, _, err := td.InteractionEvents(0)
	testassert.Must(t, err)
	count := 0
	for _, event := range events {
		if event.Kind == "message" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("concurrent retries created %d messages", count)
	}
}

func TestInteractionUncertainReservationNeverAuthorizesWrite(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	message := taskinteraction.InteractionMessage{ID: strings.Repeat("e", 32), Kind: "steer", Text: "once"}
	_, err := td.SubmitInteraction(message)
	testassert.Must(t, err)
	injector := stagefixture.Inject(stagefixture.PostLink)
	store.SetFaultInjector(injector)
	next, err := td.NextInteraction()
	if err == nil || next != nil {
		t.Fatalf("uncertain reservation authorized delivery: %+v %v", next, err)
	}
	injector.AllowPostLink()
	next, err = td.NextInteraction()
	testassert.Must(t, err)
	if next != nil {
		t.Fatal("ambiguous reservation replayed after barrier recovery")
	}
	receipt, err := td.SubmitInteraction(message)
	testassert.Must(t, err)
	if receipt.State != "unknown" {
		t.Fatalf("uncertain reservation reported as certain: %+v", receipt)
	}
}
