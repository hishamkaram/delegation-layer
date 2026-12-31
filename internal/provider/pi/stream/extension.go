package stream

import (
	pievent "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/event"
)

const extensionRole = "custom"

// applyPiExtensionMessage handles a message that an extension adds while no turn
// is open. Pi reports it as one message_start and message_end pair between
// turns, between cycles or after settlement. It reports whether it consumed the
// event; a message inside a turn stays with the turn rules.
func applyPiExtensionMessage(state *eventState, event pievent.Record) bool {
	if state.extensionMessageOpen {
		if event.Type == pievent.MessageEnd && extensionMessage(event) {
			state.extensionMessageOpen = false
			return true
		}
		if pievent.Lifecycle(event.Type) {
			state.markSemantic("extension message is incomplete")
			return true
		}
		return false
	}
	turnOpen := state.turnStarted && !state.turnEnded
	if event.Type != pievent.MessageStart || !state.sessionSeen || turnOpen || !extensionMessage(event) {
		return false
	}
	state.extensionMessageOpen = true
	return true
}

func extensionMessage(event pievent.Record) bool {
	message, ok := event.Fields["message"]
	if !ok {
		return false
	}
	decoded, err := decodePiCurrentMessage(message, false)
	return err == nil && decoded.role == extensionRole
}
