// Package delivery tracks guidance sent to one live Claude session: which
// messages still lack a final state, and whether Claude has queued the last one.
package delivery

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/provider/claude/guidance"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

const (
	orderPrefix = "delegate-order-"
	maxOpen     = 1024
	// blocked is fixed: the hook's own text may hold private data.
	blocked = "a Claude hook blocked the message"
)

// Tracker is owned by one protocol engine. Its zero value has sent nothing.
type Tracker struct {
	open map[string]string
	// sent counts guidance; asked and confirmed are the counts covered by the
	// latest order request and by the latest answered one.
	sent, asked, confirmed int
}

// Send encodes guidance and starts tracking it.
func (t *Tracker) Send(message taskinteraction.InteractionMessage, sessionID string) ([]byte, error) {
	if len(t.open) >= maxOpen {
		return nil, taskinteraction.ErrInteractionUnavailable
	}
	id, err := guidance.NativeID(message.ID)
	if err != nil {
		return nil, err
	}
	frame, err := guidance.Frame(message, sessionID)
	if err != nil {
		return nil, err
	}
	if t.open == nil {
		t.open = map[string]string{}
	}
	t.open[id] = message.ID
	t.sent++
	return frame, nil
}

// Read reports the first proof that Claude read each message.
func (t *Tracker) Read(ids ...string) []taskinteraction.InteractionEvent {
	return t.settle(ids, "acknowledged", "")
}

// Blocked reports messages that a hook kept from Claude.
func (t *Tracker) Blocked(ids ...string) []taskinteraction.InteractionEvent {
	return t.settle(ids, "rejected", blocked)
}

// settle ends tracking at the first final state, so a message named by both an
// echo and a result is reported once.
func (t *Tracker) settle(ids []string, state, reason string) []taskinteraction.InteractionEvent {
	var events []taskinteraction.InteractionEvent
	for _, id := range ids {
		messageID, tracked := t.open[id]
		if !tracked {
			continue
		}
		delete(t.open, id)
		events = append(events, taskinteraction.InteractionEvent{Kind: "delivery", Delivery: &taskinteraction.InteractionDelivery{MessageID: messageID, State: state, Reason: reason}})
	}
	return events
}

// Confirmed reports whether Claude has queued every message sent so far.
func (t *Tracker) Confirmed() bool { return t.confirmed == t.sent }

// OrderRequest returns a small control request when the last guidance has none
// yet. Claude reads input in order, so its answer proves that every earlier
// message was queued.
func (t *Tracker) OrderRequest() ([]byte, error) {
	if t.asked == t.sent {
		return nil, nil
	}
	t.asked = t.sent
	return json.Marshal(map[string]any{
		"type": "control_request", "request_id": orderPrefix + strconv.Itoa(t.sent),
		"request": map[string]string{"subtype": "get_binary_version"},
	})
}

// IsOrder reports whether a control response answers an order request.
func IsOrder(requestID string) bool { return strings.HasPrefix(requestID, orderPrefix) }

// Answer records an order answer. Success and error prove the same order.
func (t *Tracker) Answer(requestID string) {
	if count, err := strconv.Atoi(strings.TrimPrefix(requestID, orderPrefix)); err == nil && count > t.confirmed && count <= t.asked {
		t.confirmed = count
	}
}
