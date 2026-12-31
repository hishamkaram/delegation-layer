package remote

import (
	"context"
	"errors"
	"strings"
	"testing"

	peercheck "github.com/hishamkaram/delegation-layer/internal/remote/capability"
	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// releaseWith is a destination that declares capabilities and counts the
// controls it was sent.
func releaseWith(capabilities []string, sent *int) Coordinator {
	return Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
		response := remotetest.ResponseFor(request)
		if request.Operation == protocol.Hello {
			response.Capabilities = capabilities
			return response, nil
		}
		*sent++
		return response, nil
	})}
}

func replyControl(action string, answers map[string][]string) protocol.Control {
	id := strings.Repeat("e", 32)
	return protocol.Control{ID: id, Message: &taskinteraction.InteractionMessage{ID: id, Kind: "reply", RequestID: "question", Action: action, Answers: answers}}
}

func TestAReplyWithoutAnswersReachesADestinationThatTakesIt(t *testing.T) {
	previous := []string{peercheck.InteractionVersionCapability}
	current := []string{peercheck.InteractionVersionCapability, peercheck.UnansweredReplyCapability}
	for _, test := range []struct {
		name         string
		control      protocol.Control
		capabilities []string
	}{
		{"answers to the previous release", replyControl("", map[string][]string{"color": {"Blue"}}), previous},
		{"decline to this release", replyControl("decline", nil), current},
		{"skip to this release", replyControl("", map[string][]string{}), current},
	} {
		t.Run(test.name, func(t *testing.T) {
			reference, _ := testReference(t)
			sent := 0
			if _, err := releaseWith(test.capabilities, &sent).Control(t.Context(), reference, protocol.Reply, test.control); err != nil || sent != 1 {
				t.Fatalf("sent %d, error = %v", sent, err)
			}
		})
	}
}

func TestAReplyWithoutAnswersIsNotSavedForAnEarlierRelease(t *testing.T) {
	for name, control := range map[string]protocol.Control{"decline": replyControl("decline", nil), "skip": replyControl("", nil)} {
		t.Run(name, func(t *testing.T) {
			reference, _ := testReference(t)
			sent := 0
			earlier := releaseWith([]string{peercheck.InteractionVersionCapability}, &sent)
			_, err := earlier.Control(t.Context(), reference, protocol.Reply, control)
			if !errors.Is(err, peercheck.ErrCapabilityUnsupported) || !strings.Contains(err.Error(), "nothing was sent") || sent != 0 {
				t.Fatalf("sent %d, error = %v", sent, err)
			}
			// The same ID is still free for an answer.
			if _, err = earlier.Control(t.Context(), reference, protocol.Reply, replyControl("", map[string][]string{"color": {"Blue"}})); err != nil || sent != 1 {
				t.Fatalf("answer after the refusal: sent %d, error = %v", sent, err)
			}
		})
	}
}
