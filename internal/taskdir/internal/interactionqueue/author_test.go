package interactionqueue_test

import (
	"errors"
	"strings"
	"testing"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func storedAuthor(t *testing.T, td *taskdir.TaskDir, id string) string {
	t.Helper()
	events, _, err := td.InteractionEvents(0)
	testassert.Must(t, err)
	for _, event := range events {
		if event.Message != nil && event.Message.ID == id {
			return event.Message.Author
		}
	}
	t.Fatalf("message %s was not stored", id)
	return ""
}

func TestRepeatNeedsTheSameAuthor(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	message := taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "guidance", Author: "person"}
	for range 2 {
		receipt, err := td.SubmitInteractionContext(t.Context(), message, nil)
		testassert.Must(t, err)
		if receipt.AuthorDropped || receipt.Delivery.State != "queued" {
			t.Fatalf("receipt = %+v", receipt)
		}
	}
	if stored := storedAuthor(t, td, message.ID); stored != "person" {
		t.Fatalf("stored author = %q", stored)
	}
	message.Author = "lead"
	if _, err := td.SubmitInteraction(message); !errors.Is(err, taskinteraction.ErrInteractionConflict) {
		t.Fatalf("another author reused the ID: %v", err)
	}
}

func TestPreviousRunnerGetsTheMessageWithoutItsAuthor(t *testing.T) {
	_, td := interactionfixture.StartPrevious(t, interactionfixture.DefaultBudget)
	message := taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "guidance", Author: "person"}
	for range 2 {
		receipt, err := td.SubmitInteractionContext(t.Context(), message, nil)
		testassert.Must(t, err)
		if !receipt.AuthorDropped || receipt.Delivery.State != "queued" {
			t.Fatalf("receipt = %+v", receipt)
		}
	}
	if stored := storedAuthor(t, td, message.ID); stored != "" {
		t.Fatalf("wrote author %q for a runner that rejects it", stored)
	}
}

func TestUnsafeAuthorIsRefused(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	_, err := td.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "guidance", Author: "le\nad"})
	if !errors.Is(err, taskinteraction.ErrInteractionRequest) {
		t.Fatalf("unsafe author: %v", err)
	}
}
