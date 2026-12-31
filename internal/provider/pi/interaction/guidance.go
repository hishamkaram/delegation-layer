package interaction

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// maxGuidance bounds the messages whose fate Pi has not reported yet.
const maxGuidance = 1024

// guidance follows messages sent into Pi's steering list. Pi reports the whole
// list after every change and takes one message out when the model run receives
// it, so an empty list means that every message Pi accepted was delivered. The
// list holds no message IDs and extensions can add to it or rewrite it, so a
// single delivery cannot be tied to one message.
type guidance struct {
	sent     []sentMessage
	waiting  int
	removals int
}

type sentMessage struct {
	id       string
	accepted bool
	// removals is how many messages had left the list when this one was sent.
	removals int
}

func (g *guidance) full() bool { return len(g.sent) >= maxGuidance }

func (g *guidance) add(id string) {
	g.sent = append(g.sent, sentMessage{id: id, removals: g.removals})
}

// unanswered reports whether Pi still owes an answer to a sent message.
func (g *guidance) unanswered() bool {
	return slices.ContainsFunc(g.sent, func(m sentMessage) bool { return !m.accepted })
}

// observeList takes the length of Pi's steering list after a change.
func (g *guidance) observeList(length int) []interaction.InteractionDelivery {
	g.removals += max(0, g.waiting-length)
	g.waiting = length
	return g.acknowledge()
}

// accept records that Pi put the message in its list.
func (g *guidance) accept(index int) []interaction.InteractionDelivery {
	g.sent[index].accepted = true
	return g.acknowledge()
}

// refuse ends a message that Pi did not put in its list.
func (g *guidance) refuse(index int, reason string) interaction.InteractionDelivery {
	delivery := interaction.InteractionDelivery{MessageID: g.sent[index].id, State: "rejected", Reason: reason}
	g.sent = slices.Delete(g.sent, index, index+1)
	return delivery
}

func (g *guidance) find(id string) int {
	return slices.IndexFunc(g.sent, func(m sentMessage) bool { return m.id == id && !m.accepted })
}

func (g *guidance) acknowledge() []interaction.InteractionDelivery {
	if g.waiting > 0 {
		return nil
	}
	return g.take(func(m sentMessage) bool { return m.accepted }, "acknowledged", "")
}

// unread ends the messages that Pi certainly never took out of its list,
// because nothing left the list after they were sent. The run must be over.
func (g *guidance) unread() []interaction.InteractionDelivery {
	return g.take(func(m sentMessage) bool { return m.accepted && m.removals == g.removals }, "rejected", reasonUnread)
}

func (g *guidance) take(match func(sentMessage) bool, state, reason string) []interaction.InteractionDelivery {
	var deliveries []interaction.InteractionDelivery
	g.sent = slices.DeleteFunc(g.sent, func(m sentMessage) bool {
		if !match(m) {
			return false
		}
		deliveries = append(deliveries, interaction.InteractionDelivery{MessageID: m.id, State: state, Reason: reason})
		return true
	})
	return deliveries
}
