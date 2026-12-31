package interactioninput

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
)

func TestInteractionMessageTypedInputUsesExistingDecoder(t *testing.T) {
	id := strings.Repeat("a", 32)
	message, err := Read(commandinput.Values{Command: "steer", MessageID: id, BriefBytes: []byte("exact guidance")}, author.CLI)
	if err != nil || message.Text != "exact guidance" || message.ID != id || message.Author != author.CLI {
		t.Fatalf("typed steering = %+v, %v", message, err)
	}
	if _, err = Read(commandinput.Values{Command: "reply", AnswersBytes: []byte(`{"unknown":true}`)}, author.CLI); err == nil {
		t.Fatal("reply bypassed the strict answer decoder")
	}
	dismissed := commandinput.Values{Command: "reply"}
	dismissed.RequestID, dismissed.Dismissal = "question", "decline"
	if message, err = Read(dismissed, author.CLI); err != nil || message.Action != "decline" || message.RequestID != "question" || message.Answers != nil {
		t.Fatalf("dismissed request = %+v, %v", message, err)
	}
	chosen := commandinput.Values{Command: "steer", BriefBytes: []byte("exact guidance")}
	chosen.Author = "lead"
	if message, err = Read(chosen, author.CLI); err != nil || message.Author != "lead" {
		t.Fatalf("chosen author = %q, %v", message.Author, err)
	}
}
