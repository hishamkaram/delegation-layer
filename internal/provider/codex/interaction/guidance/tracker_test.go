package guidance

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

var (
	message = strings.Repeat("a", 32)
	foreign = strings.Repeat("b", 32)
)

func TestOnlyTheFirstReturnOfASentMessageIsProof(t *testing.T) {
	for name, acceptFirst := range map[string]bool{"accepted first": true, "returned first": false} {
		t.Run(name, func(t *testing.T) {
			tracker := New()
			requireError(t, tracker.Send(message), nil)
			if acceptFirst {
				requireError(t, tracker.Accepted(message), nil)
			}
			requireReturned(t, tracker, message, true, nil)
			if !acceptFirst {
				requireError(t, tracker.Accepted(message), nil)
			}
			requireReturned(t, tracker, message, false, nil)
			requireReturned(t, tracker, foreign, false, nil)
		})
	}
}

func TestRefusalAndReturnExcludeEachOther(t *testing.T) {
	refused := New()
	requireError(t, refused.Send(message), nil)
	requireError(t, refused.Refused(message), nil)
	requireReturned(t, refused, message, false, taskinteraction.ErrInteractionConflict)

	returned := New()
	requireError(t, returned.Send(message), nil)
	requireReturned(t, returned, message, true, nil)
	requireError(t, returned.Refused(message), taskinteraction.ErrInteractionConflict)
}

func TestRequestsAreAnsweredOnceAndOnlyWhenSent(t *testing.T) {
	tracker := New()
	requireError(t, tracker.Accepted(foreign), taskinteraction.ErrInteractionRequest)
	requireError(t, tracker.Refused(foreign), taskinteraction.ErrInteractionRequest)
	requireError(t, tracker.Send(message), nil)
	requireError(t, tracker.Send(message), taskinteraction.ErrInteractionConflict)
	requireError(t, tracker.Accepted(message), nil)
	requireError(t, tracker.Accepted(message), taskinteraction.ErrInteractionConflict)
}

// Sealed output holds no sent requests, so a Delegate message ID stands for
// one and any other ID stays foreign.
func TestReplayRecognizesDelegateMessageIDs(t *testing.T) {
	tracker := NewReplay()
	requireReturned(t, tracker, message, true, nil)
	requireReturned(t, tracker, message, false, nil)
	requireReturned(t, tracker, "another-client-message", false, nil)
	requireError(t, tracker.Accepted(message), nil)
	requireError(t, tracker.Accepted("another-client-message"), taskinteraction.ErrInteractionRequest)
}

func TestTrackedMessagesAreBounded(t *testing.T) {
	tracker := New()
	for index := range cxcontract.MaxTrackedItems {
		requireError(t, tracker.Send(fmt.Sprintf("%032x", index)), nil)
	}
	requireError(t, tracker.Send(message), taskinteraction.ErrInteractionUnavailable)
}

func requireReturned(t *testing.T, tracker *Tracker, id string, want bool, wantErr error) {
	t.Helper()
	returned, err := tracker.Returned(id)
	if returned != want {
		t.Fatalf("returned=%t, want %t", returned, want)
	}
	requireError(t, err, wantErr)
}

func requireError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) || (want == nil && err != nil) {
		t.Fatalf("err=%v, want %v", err, want)
	}
}
