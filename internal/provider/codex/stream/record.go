package stream

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/accounting"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxevent "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/event"
	cxoutcome "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/outcome"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// currentEventState deliberately retains only lifecycle facts, relevant
// agent-message identities, and offsets for the selected final record. The
// sealed reader is reopened for hashing and output after semantic evaluation.
type currentEventState struct {
	threadID         string
	threadSeen       bool
	turnStarted      bool
	turnCompleted    bool
	terminalFailed   bool
	interrupted      bool
	semantic         error
	final            currentFinal
	usage            *accounting.Totals
	requireItemStart bool
	items            map[string]currentItemState
}

type currentFinal struct {
	start    int64
	end      int64
	id       string
	nonblank bool
	seen     bool
}

type currentItemState struct {
	started   bool
	updated   bool
	completed bool
}

func newCurrentEventState(requireItemStart bool) currentEventState {
	return currentEventState{requireItemStart: requireItemStart, items: make(map[string]currentItemState)}
}

func (s *currentEventState) markCurrentSemantic(reason string) {
	if s.semantic == nil {
		s.semantic = fmt.Errorf("invalid current Codex JSONL evidence: %s", reason)
	}
}

func (s *currentEventState) markCurrentFault(err error) {
	if s.semantic == nil {
		s.semantic = err
	}
}

func (s currentEventState) semanticFault() bool { return s.semantic != nil }

func parseCurrentStdout(reader io.Reader, requireItemStart bool) (currentEventState, error) {
	state := newCurrentEventState(requireItemStart)
	semanticErr, readErr := providerjson.ReadRecords(reader, func(value providerjson.Value, _ uint64) error {
		return processCurrentRecord(&state, value)
	})
	if state.semantic == nil && semanticErr != nil {
		state.markCurrentFault(semanticErr)
	}
	if readErr != nil {
		return state, fmt.Errorf("reading current Codex stdout: %w", readErr)
	}
	return state, nil
}

func processCurrentRecord(state *currentEventState, value providerjson.Value) error {
	if state.semantic != nil {
		return state.semantic
	}
	typeFields, err := value.Object("type")
	if err != nil {
		state.markCurrentFault(err)
		return state.semantic
	}
	typeName, err := streamfield.RequiredString(typeFields, "type", streamfield.MaxItemTypeBytes)
	if err != nil {
		state.markCurrentFault(err)
		return state.semantic
	}
	switch typeName {
	case cxevent.ThreadStarted:
		return currentThreadStarted(state, value)
	case cxevent.TurnStarted:
		return currentTurnStarted(state)
	case cxevent.TurnCompleted:
		return currentTurnCompleted(state, value)
	case cxevent.TurnFailed:
		return currentTurnFailed(state, value)
	case cxevent.ItemStarted, cxevent.ItemUpdated, streamfield.ItemCompleted:
		return currentItemEvent(state, value, typeName)
	case cxevent.Error:
		return currentErrorEvent(state, value)
	case "turn.interrupted", "turn.cancelled", "turn.aborted":
		return currentInterrupted(state)
	default:
		if strings.HasPrefix(typeName, "thread.") || strings.HasPrefix(typeName, "turn.") {
			state.markCurrentSemantic("unknown thread/turn lifecycle event: " + typeName)
		}
	}
	return state.semantic
}

func currentThreadStarted(state *currentEventState, value providerjson.Value) error {
	if state.threadSeen {
		state.markCurrentSemantic("multiple thread.started events")
		return state.semantic
	}
	fields, err := value.Object("thread_id")
	if err != nil {
		state.markCurrentFault(err)
		return state.semantic
	}
	threadID, err := streamfield.RequiredString(fields, "thread_id", streamfield.MaxItemIDBytes)
	if err != nil {
		state.markCurrentSemantic("thread.started thread_id is not a string")
		return state.semantic
	}
	if !cxcontract.ValidThreadID(threadID) {
		state.markCurrentSemantic("thread.started thread_id is not a UUID")
		return state.semantic
	}
	state.threadSeen = true
	state.threadID = threadID
	return nil
}

func currentTurnStarted(state *currentEventState) error {
	if !state.threadSeen {
		state.markCurrentSemantic("turn.started precedes thread.started")
		return state.semantic
	}
	if state.turnStarted || state.turnCompleted || state.terminalFailed || state.interrupted {
		state.markCurrentSemantic("duplicate or late turn.started event")
		return state.semantic
	}
	state.turnStarted = true
	return nil
}

func currentTurnCompleted(state *currentEventState, value providerjson.Value) error {
	if !state.threadSeen || !state.turnStarted {
		state.markCurrentSemantic("turn.completed has no active turn")
		return state.semantic
	}
	if state.turnCompleted || state.terminalFailed || state.interrupted {
		state.markCurrentSemantic("conflicting turn terminal events")
		return state.semantic
	}
	fields, err := value.Object("status")
	if err != nil {
		state.markCurrentFault(err)
		return state.semantic
	}
	if status, ok := fields["status"]; ok {
		decoded, decodeErr := status.String(streamfield.MaxItemTypeBytes)
		if decodeErr != nil {
			state.markCurrentSemantic("turn.completed status is not a string")
			return state.semantic
		}
		if decoded != "" && decoded != "completed" {
			state.interrupted = true
			return nil
		}
	}
	// Usage is advisory. Validate the whole record above, but isolate the
	// selected usage member so a null, malformed, or duplicate optional usage
	// value becomes unreliable metadata instead of rejecting an otherwise
	// valid terminal answer.
	if usage := accounting.ParseCurrent(value); usage != nil {
		state.usage = usage
	}
	state.turnCompleted = true
	return nil
}

func currentTurnFailed(state *currentEventState, value providerjson.Value) error {
	if !state.threadSeen || !state.turnStarted {
		state.markCurrentSemantic("turn.failed has no active turn")
		return state.semantic
	}
	if state.terminalFailed || state.turnCompleted || state.interrupted {
		state.markCurrentSemantic("conflicting turn terminal events")
		return state.semantic
	}
	fields, err := value.Object("error")
	if err != nil {
		state.markCurrentFault(err)
		return state.semantic
	}
	errorValue, ok := fields["error"]
	if !ok {
		state.markCurrentSemantic("turn.failed error is missing")
		return state.semantic
	}
	errorFields, err := errorValue.Object("message")
	if err != nil {
		state.markCurrentSemantic("turn.failed error is not an object")
		return state.semantic
	}
	if _, err = streamfield.RequiredString(errorFields, "message", cxcontract.MaxInteractionQuestionText); err != nil {
		state.markCurrentSemantic("turn.failed error message is not a string")
		return state.semantic
	}
	state.terminalFailed = true
	return nil
}

func currentErrorEvent(state *currentEventState, value providerjson.Value) error {
	fields, err := value.Object("message")
	if err != nil {
		state.markCurrentFault(err)
		return state.semantic
	}
	if _, err = streamfield.RequiredString(fields, "message", cxcontract.MaxInteractionQuestionText); err != nil {
		state.markCurrentSemantic("error message is not a string")
		return state.semantic
	}
	if state.turnCompleted {
		state.markCurrentSemantic("error event follows turn completion")
	}
	return state.semantic
}

func currentInterrupted(state *currentEventState) error {
	if !state.threadSeen || !state.turnStarted || state.turnCompleted || state.terminalFailed || state.interrupted {
		state.markCurrentSemantic("conflicting turn interruption")
		return state.semantic
	}
	state.interrupted = true
	return nil
}

func currentItemEvent(state *currentEventState, value providerjson.Value, eventType string) error {
	itemValue, typeName, err := currentEventItem(value)
	if err != nil {
		state.markCurrentFault(err)
		return state.semantic
	}
	if state.threadSeen && !state.turnStarted && eventType == streamfield.ItemCompleted && typeName == "error" {
		if err := currentErrorItemMessage(itemValue); err != nil {
			state.markCurrentFault(err)
		}
		return state.semantic
	}
	if !state.threadSeen || !state.turnStarted || state.turnCompleted || state.terminalFailed || state.interrupted {
		state.markCurrentSemantic("item event is outside the active turn")
		return state.semantic
	}
	if typeName != streamfield.AgentMessage {
		if typeName == "error" {
			if err := currentErrorItemMessage(itemValue); err != nil {
				state.markCurrentFault(err)
			}
		}
		return state.semantic
	}
	return currentAgentMessageEvent(state, itemValue, value, eventType)
}

func currentEventItem(value providerjson.Value) (providerjson.Value, string, error) {
	fields, err := value.Object("item")
	if err != nil {
		return providerjson.Value{}, "", err
	}
	item, ok := fields["item"]
	if !ok {
		return item, "", errors.New("item event has no item")
	}
	types, err := item.Object("type")
	if err != nil {
		return item, "", errors.New("item event item is not an object")
	}
	name, err := streamfield.RequiredString(types, "type", streamfield.MaxItemTypeBytes)
	if err != nil || name == "" {
		return item, "", errors.New("item type is not a nonempty string")
	}
	return item, name, nil
}

func currentErrorItemMessage(itemValue providerjson.Value) error {
	fields, err := itemValue.Object("type", "message")
	if err != nil {
		return errors.New("error item is not a valid object")
	}
	if _, err = streamfield.RequiredString(fields, "message", cxcontract.MaxInteractionQuestionText); err != nil {
		return errors.New("error item message is not a string")
	}
	return nil
}

func currentAgentMessageEvent(state *currentEventState, itemValue providerjson.Value, record providerjson.Value, eventType string) error {
	selected := []string{"type", "id"}
	if eventType == streamfield.ItemCompleted {
		selected = append(selected, "text")
	}
	fields, err := itemValue.Object(selected...)
	if err != nil {
		state.markCurrentFault(err)
		return state.semantic
	}
	id, err := streamfield.RequiredString(fields, "id", streamfield.MaxItemIDBytes)
	if err != nil || id == "" {
		state.markCurrentSemantic("agent_message id is not a nonempty string")
		return state.semantic
	}
	if len(id) > streamfield.MaxItemIDBytes {
		state.markCurrentSemantic("agent_message id exceeds bounded size")
		return state.semantic
	}
	itemState, known := state.items[id]
	if !known && len(state.items) >= cxcontract.MaxTrackedItems {
		state.markCurrentSemantic("agent_message identity state exceeds bounded count")
		return state.semantic
	}
	if err = transitionCurrentItem(&itemState, eventType, state.requireItemStart); err != nil {
		state.markCurrentFault(err)
		return state.semantic
	}
	state.items[id] = itemState
	if eventType != streamfield.ItemCompleted {
		return nil
	}
	textValue, ok := fields["text"]
	if !ok {
		state.markCurrentSemantic("agent_message text is missing")
		return state.semantic
	}
	nonblank, err := textValue.Nonblank()
	if err != nil {
		state.markCurrentSemantic("agent_message text is not a string")
		return state.semantic
	}
	state.final = currentFinal{start: record.Start, end: record.End, id: id, nonblank: nonblank, seen: true}
	return nil
}

func transitionCurrentItem(item *currentItemState, eventType string, requireStart bool) error {
	switch eventType {
	case cxevent.ItemStarted:
		if item.started || item.completed {
			return errors.New("duplicate agent_message item.started event")
		}
		item.started = true
	case cxevent.ItemUpdated:
		if !item.started {
			return errors.New("agent_message item.updated precedes item.started")
		}
		if item.completed {
			return errors.New("agent_message item.updated follows completion")
		}
		item.updated = true
	case streamfield.ItemCompleted:
		if requireStart && !item.started {
			return errors.New("agent_message item.completed precedes item.started")
		}
		if item.completed {
			return errors.New("duplicate agent_message item.completed event")
		}
		item.completed = true
	default:
		return errors.New("unknown agent_message item event")
	}
	return nil
}

func currentRefusalFor(input predicate.Input, state currentEventState, provider string) string {
	if refusal := cxoutcome.SealRefusal(input.Seal); refusal != "" {
		return refusal
	}
	if state.semanticFault() {
		return cxoutcome.Malformed
	}
	if state.terminalFailed || state.interrupted {
		return cxoutcome.ProviderFailed
	}
	if !state.threadSeen || !state.turnStarted {
		return cxoutcome.Malformed
	}
	if !cxoutcome.IdentityMatchesForProvider(input, state.threadID, provider) {
		return cxoutcome.Identity
	}
	if !state.turnCompleted {
		return cxoutcome.Incomplete
	}
	if !state.final.seen || !state.final.nonblank {
		return cxoutcome.Empty
	}
	return ""
}
