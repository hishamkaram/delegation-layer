package interactioninput

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func TestInteractionMessageTypedInputUsesExistingDecoder(t *testing.T) {
	id := strings.Repeat("a", 32)
	message, err := Read(commandinput.Values{Command: "steer", MessageID: id, BriefBytes: []byte("exact guidance")})
	if err != nil || message.Text != "exact guidance" || message.ID != id {
		t.Fatalf("typed steering = %+v, %v", message, err)
	}
	if _, err := Read(commandinput.Values{Command: "reply", AnswersBytes: []byte(`{"unknown":true}`)}); err == nil {
		t.Fatal("reply bypassed the strict answer decoder")
	}
}
