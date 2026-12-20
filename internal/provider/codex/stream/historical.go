package stream

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/provider/codex/accounting"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxevent "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/event"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

type eventState struct {
	threadID       string
	threadSeen     bool
	turnStarted    bool
	turnCompleted  bool
	terminalFailed bool
	interrupted    bool
	semantic       error
	finalMessage   []byte
	finalSeen      bool
	usage          *accounting.Totals
	items          map[string]itemState
}

type itemState struct {
	typeName  string
	started   bool
	updated   bool
	completed bool
}

func newEventState() eventState {
	return eventState{items: make(map[string]itemState)}
}

func (s *eventState) markSemantic(reason string) {
	if s.semantic == nil {
		s.semantic = fmt.Errorf("invalid codex JSONL evidence: %s", reason)
	}
}

func (s eventState) semanticFault() bool { return s.semantic != nil }

// parseStdout consumes all available bytes, retaining at most one bounded
// event line and the final answer candidate. Semantic faults remain recorded
// while the stream is drained so the core can safely close and seal capture.
func parseStdout(reader io.Reader) (eventState, error) {
	state := newEventState()
	semanticErr, readErr := providerjson.ReadJSONL(reader, cxcontract.MaxEventLineBytes, func(line []byte) error {
		return processEventLine(&state, line)
	})
	if state.semantic == nil && semanticErr != nil {
		if errors.Is(semanticErr, providerjson.ErrJSONLLineTooLong) {
			state.markSemantic("event line exceeds 1 MiB")
		} else {
			state.markSemantic(semanticErr.Error())
		}
	}
	if readErr != nil {
		return state, fmt.Errorf("reading codex stdout: %w", readErr)
	}
	return state, nil
}

func processEventLine(state *eventState, line []byte) error {
	// Once a permanent semantic fault is known, no later event can restore a
	// publishable result. Keep consuming bytes for real reader faults, but do
	// not parse or retain any more event state.
	if state.semantic != nil {
		return state.semantic
	}
	if len(bytes.TrimSpace(line)) == 0 {
		state.markSemantic("blank JSONL event line")
		return state.semantic
	}
	if !utf8.Valid(line) {
		state.markSemantic("event line is not valid UTF-8")
		return state.semantic
	}
	event, err := cxevent.Decode(line)
	if err != nil {
		state.markSemantic(err.Error())
		return state.semantic
	}
	applyEvent(state, event)
	return state.semantic
}

func applyEvent(state *eventState, event cxevent.Event) {
	if state.semantic != nil {
		return
	}
	switch event.Type {
	case cxevent.ThreadStarted:
		applyThreadStarted(state, event.Fields)
	case cxevent.TurnStarted:
		applyTurnStarted(state)
	case cxevent.TurnCompleted:
		applyTurnCompleted(state, event.Fields)
	case cxevent.TurnFailed:
		applyTurnFailed(state, event.Fields)
	case cxevent.ItemStarted, cxevent.ItemUpdated, streamfield.ItemCompleted:
		applyItemEvent(state, event.Type, event.Fields)
	case cxevent.Error:
		applyErrorEvent(state, event.Fields)
	case "turn.interrupted", "turn.cancelled", "turn.aborted":
		applyInterrupted(state)
	default:
		// Ordinary telemetry and item extensions are tolerated. A new lifecycle
		// name could carry a terminal state, so preserve ambiguity as a semantic
		// rejection instead of silently accepting a successful turn.
		if strings.HasPrefix(event.Type, "thread.") || strings.HasPrefix(event.Type, "turn.") {
			state.markSemantic("unknown thread/turn lifecycle event: " + event.Type)
		}
	}
}

func applyThreadStarted(state *eventState, fields map[string]json.RawMessage) {
	if state.threadSeen {
		state.markSemantic("multiple thread.started events")
		return
	}
	threadID, err := cxevent.RequiredString(fields, "thread_id")
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	if !cxcontract.ValidThreadID(threadID) {
		state.markSemantic("thread.started thread_id is not a UUID")
		return
	}
	state.threadSeen = true
	state.threadID = threadID
}

func applyTurnStarted(state *eventState) {
	if !state.threadSeen {
		state.markSemantic("turn.started precedes thread.started")
		return
	}
	if state.turnStarted || state.turnCompleted || state.terminalFailed || state.interrupted {
		state.markSemantic("duplicate or late turn.started event")
		return
	}
	state.turnStarted = true
}

func applyTurnCompleted(state *eventState, fields map[string]json.RawMessage) {
	if !state.threadSeen || !state.turnStarted {
		state.markSemantic("turn.completed has no active turn")
		return
	}
	if state.turnCompleted || state.terminalFailed || state.interrupted {
		state.markSemantic("conflicting turn terminal events")
		return
	}
	if rawStatus, ok := fields["status"]; ok {
		status, err := cxevent.DecodeString(rawStatus)
		if err != nil {
			state.markSemantic("turn.completed status is not a string")
			return
		}
		if status != "" && status != "completed" {
			state.interrupted = true
			return
		}
	}
	usage, err := accounting.ParseLegacy(fields)
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	state.turnCompleted = true
	state.usage = usage
}

func applyTurnFailed(state *eventState, fields map[string]json.RawMessage) {
	if !state.threadSeen || !state.turnStarted {
		state.markSemantic("turn.failed has no active turn")
		return
	}
	if state.terminalFailed || state.turnCompleted || state.interrupted {
		state.markSemantic("conflicting turn terminal events")
		return
	}
	if rawError, ok := fields["error"]; ok {
		var errorFields map[string]json.RawMessage
		if err := json.Unmarshal(rawError, &errorFields); err != nil || errorFields == nil {
			state.markSemantic("turn.failed error is not an object")
			return
		}
		if _, err := cxevent.RequiredString(errorFields, "message"); err != nil {
			state.markSemantic("turn.failed error message is not a string")
			return
		}
	} else {
		state.markSemantic("turn.failed error is missing")
		return
	}
	state.terminalFailed = true
}

func applyErrorEvent(state *eventState, fields map[string]json.RawMessage) {
	if _, err := cxevent.RequiredString(fields, "message"); err != nil {
		state.markSemantic("error message is not a string")
		return
	}
	if state.turnCompleted {
		state.markSemantic("error event follows turn completion")
	}
}

func applyInterrupted(state *eventState) {
	if !state.threadSeen || !state.turnStarted || state.turnCompleted || state.terminalFailed || state.interrupted {
		state.markSemantic("conflicting turn interruption")
		return
	}
	state.interrupted = true
}

func applyItemEvent(state *eventState, eventType string, fields map[string]json.RawMessage) {
	eventItem, err := decodeItemEvent(fields, eventType)
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	// Codex may publish configuration warnings as completed error items
	// between thread.started and turn.started. They are diagnostics for the
	// upcoming turn, not turn items; retain the strict lifecycle checks for all
	// other pre-turn records.
	if state.threadSeen && !state.turnStarted && eventType == streamfield.ItemCompleted && eventItem.typeName == "error" {
		return
	}
	applyActiveItemEvent(state, eventType, eventItem)
}

func applyActiveItemEvent(state *eventState, eventType string, eventItem itemEvent) {
	if !state.threadSeen || !state.turnStarted || state.turnCompleted || state.terminalFailed || state.interrupted {
		state.markSemantic("item event is outside the active turn")
		return
	}
	itemValue, knownItem := state.items[eventItem.id]
	if !knownItem && len(state.items) >= cxcontract.MaxTrackedItems {
		state.markSemantic("item identity state exceeds bounded count")
		return
	}
	if itemValue.typeName != "" && itemValue.typeName != eventItem.typeName {
		state.markSemantic("item id changed type")
		return
	}
	itemValue.typeName = eventItem.typeName
	if err := transitionItem(&itemValue, eventType); err != nil {
		state.markSemantic(err.Error())
		return
	}
	if eventType == streamfield.ItemCompleted && eventItem.typeName == streamfield.AgentMessage {
		// Only the candidate selected by the native processor is retained;
		// started and updated item text is intentionally discarded.
		state.finalMessage = []byte(eventItem.text)
		state.finalSeen = true
	}
	state.items[eventItem.id] = itemValue
}

type itemEvent struct {
	id       string
	typeName string
	text     string
}

func decodeItemEvent(fields map[string]json.RawMessage, eventType string) (itemEvent, error) {
	rawItem, ok := fields["item"]
	if !ok {
		return itemEvent{}, errors.New("item event has no item")
	}
	var item map[string]json.RawMessage
	if err := json.Unmarshal(rawItem, &item); err != nil || item == nil {
		return itemEvent{}, errors.New("item event item is not an object")
	}
	itemID, err := cxevent.RequiredString(item, "id")
	if err != nil || itemID == "" {
		return itemEvent{}, errors.New("item id is not a nonempty string")
	}
	if len(itemID) > streamfield.MaxItemIDBytes {
		return itemEvent{}, errors.New("item id exceeds bounded size")
	}
	typeName, err := cxevent.RequiredString(item, "type")
	if err != nil || typeName == "" {
		return itemEvent{}, errors.New("item type is not a nonempty string")
	}
	if len(typeName) > streamfield.MaxItemTypeBytes {
		return itemEvent{}, errors.New("item type exceeds bounded size")
	}
	text := ""
	if typeName == streamfield.AgentMessage && eventType == streamfield.ItemCompleted {
		var textErr error
		text, textErr = cxevent.RequiredString(item, "text")
		if textErr != nil {
			return itemEvent{}, errors.New("agent_message text is not a string")
		}
	}
	if typeName == "error" {
		if _, err := cxevent.RequiredString(item, "message"); err != nil {
			return itemEvent{}, errors.New("error item message is not a string")
		}
	}
	return itemEvent{id: itemID, typeName: typeName, text: text}, nil
}

func transitionItem(item *itemState, eventType string) error {
	switch eventType {
	case cxevent.ItemStarted:
		if item.started || item.completed {
			return errors.New("duplicate item.started event")
		}
		item.started = true
	case cxevent.ItemUpdated:
		if item.completed {
			return errors.New("item.updated follows completion")
		}
		item.updated = true
	case streamfield.ItemCompleted:
		if item.completed {
			return errors.New("duplicate item.completed event")
		}
		item.completed = true
	default:
		return errors.New("unknown item event")
	}
	return nil
}
