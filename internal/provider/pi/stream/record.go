package stream

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/provider/pi/accounting"
	answertext "github.com/hishamkaram/delegation-layer/internal/provider/pi/answer"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pievent "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/event"
	"github.com/hishamkaram/delegation-layer/internal/provider/pi/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// stopReasonLength ends a turn at the model's output limit.
const stopReasonLength = "length"

func parseStdout(reader io.Reader, options ...parserOptions) (eventState, error) {
	state := eventState{current: true, allowNativeRetry: true, settledTerminal: true, rejectTrailingRetryEnd: true, requireAgentEndErrorMatch: true}
	if len(options) > 0 {
		state.nativeOutcome = options[0].nativeOutcome
		state.extensionMessages = options[0].extensionMessages
	}
	semanticErr, readErr := providerjson.ReadRecords(reader, func(value providerjson.Value, _ uint64) error {
		if state.semanticErr != nil {
			return state.semanticErr
		}
		if value.Start == value.End {
			state.markSemantic("blank JSONL event line")
			return state.semanticErr
		}
		return processPiCurrentRecord(&state, value)
	})
	if state.semanticErr == nil && semanticErr != nil {
		state.markSemantic(semanticErr.Error())
	}
	if readErr != nil {
		return state, fmt.Errorf("reading Pi stdout: %w", readErr)
	}
	return state, nil
}

func processPiCurrentRecord(state *eventState, value providerjson.Value) error {
	event, err := pievent.DecodeRecord(value, state.nativeOutcome)
	if err != nil {
		state.markSemantic(err.Error())
		return state.semanticErr
	}
	applyPiCurrentEvent(state, event)
	return state.semanticErr
}

func applyPiCurrentEvent(state *eventState, event pievent.Record) {
	if state.semanticErr != nil {
		return
	}
	if state.nativeOutcome && piCurrentObservationalEvent(event.Type) {
		return
	}
	if state.extensionMessages && applyPiExtensionMessage(state, event) {
		return
	}
	if state.agentSettled && state.settledTerminal {
		state.markSemantic("event appears after agent_settled")
		return
	}
	if state.agentEnded {
		if event.Type == pievent.AgentStart {
			beginPiCurrentCycle(state)
			applyPiCurrentAgentStart(state)
			return
		}
		applyPiCurrentAfterAgentEnd(state, event)
		return
	}
	applyPiCurrentBeforeAgentEnd(state, event)
}

func applyPiCurrentBeforeAgentEnd(state *eventState, event pievent.Record) {
	switch event.Type {
	case pievent.Session:
		applyPiCurrentSession(state, event.Fields)
	case pievent.AgentStart:
		applyPiCurrentAgentStart(state)
	case pievent.TurnStart:
		applyPiCurrentTurnStart(state)
	case pievent.MessageStart, pievent.MessageUpdate, pievent.MessageEnd:
		applyPiCurrentMessageEvent(state, event)
	case pievent.TurnEnd:
		applyPiCurrentTurnEnd(state, event.Fields)
	case pievent.AgentEnd:
		applyPiCurrentAgentEnd(state, event.Fields)
	case pievent.AutoRetryStart, pievent.AutoRetryEnd:
		applyPiCurrentRetryEvent(state, event)
	case pievent.Error:
		applyPiCurrentError(state)
	default:
		applyPiCurrentUnknownEvent(state, event.Type)
	}
}

func applyPiCurrentMessageEvent(state *eventState, event pievent.Record) {
	switch event.Type {
	case pievent.MessageStart:
		applyPiCurrentMessageStart(state, event.Fields)
	case pievent.MessageUpdate:
		applyPiCurrentMessageUpdate(state, event.Fields, event.Value)
	case pievent.MessageEnd:
		applyPiCurrentMessageEnd(state, event.Fields)
	}
}

func applyPiCurrentRetryEvent(state *eventState, event pievent.Record) {
	if event.Type == pievent.AutoRetryStart {
		applyPiCurrentRetryStart(state)
		return
	}
	// Completion telemetry belongs to the active retry cycle. Its payload
	// is provider-owned and does not establish success by itself.
	if !state.agentStarted {
		state.markSemantic("auto_retry_end appears outside an active cycle")
		return
	}
	applyPiCurrentRetryOutcome(state, event.Fields)
}

func applyPiCurrentError(state *eventState) {
	state.providerFail = true
	state.stickyProviderFail = true
}

func applyPiCurrentUnknownEvent(state *eventState, typeName string) {
	if strings.HasPrefix(typeName, "session_") || strings.HasPrefix(typeName, "agent_") || strings.HasPrefix(typeName, "turn_") {
		state.markSemantic("unknown lifecycle event: " + typeName)
	}
}

func applyPiCurrentAfterAgentEnd(state *eventState, event pievent.Record) {
	switch event.Type {
	case pievent.AgentEnd:
		state.markSemantic("duplicate agent_end event")
	case pievent.AgentSettled:
		if state.agentSettled {
			state.markSemantic("duplicate agent_settled event")
			return
		}
		state.agentSettled = true
		applyPiCurrentSettledOutcome(state, event.Fields)
	case pievent.AutoRetryStart:
		applyPiCurrentRetryStart(state)
	case pievent.AutoRetryEnd:
		if state.rejectTrailingRetryEnd && !state.providerFail && !state.retryPending {
			state.markSemantic("auto_retry_end appears after agent_end")
			return
		}
		applyPiCurrentRetryOutcome(state, event.Fields)
	case pievent.Session, pievent.AgentStart, pievent.TurnStart, pievent.TurnEnd, pievent.MessageStart, pievent.MessageUpdate, pievent.MessageEnd:
		state.markSemantic("event appears after agent_end: " + event.Type)
	case pievent.Error:
		state.providerFail = true
		state.stickyProviderFail = true
	default:
		if strings.HasPrefix(event.Type, "session_") || strings.HasPrefix(event.Type, "agent_") || strings.HasPrefix(event.Type, "turn_") {
			state.markSemantic("unknown lifecycle event: " + event.Type)
		}
	}
}

func beginPiCurrentCycle(state *eventState) {
	state.agentStarted = false
	state.agentEnded = false
	state.agentSettled = false
	state.turnStarted = false
	state.turnEnded = false
	state.turnStopReason = ""
	state.turnErrorMessage = ""
	state.messageOpen = false
	state.messageUsage = nil
	state.lastMessageText = state.lastMessageText[:0]
	state.lastMessageSeen = false
	state.lastMessageStopReason = ""
	state.turnText = state.turnText[:0]
	state.agentText = state.agentText[:0]
	state.currentLastMessage = answertext.Summary{}
	state.currentTurnText = answertext.Summary{}
	state.currentAgentText = answertext.Summary{}
	state.currentTurnMessageStart = 0
	state.currentTurnMessageEnd = 0
	state.retryPending = false
	state.nativeOutcomeFailed = false
	state.turnFailed = false
	state.providerFail = state.stickyProviderFail
}

func applyPiCurrentSession(state *eventState, fields map[string]providerjson.Value) {
	if state.sessionSeen {
		state.markSemantic("multiple session events")
		return
	}
	if state.agentStarted || state.turnStarted {
		state.markSemantic("session event appears after agent start")
		return
	}
	id, err := streamfield.RequiredString(fields, "id", 128)
	if err != nil || !picontract.ValidSessionID(id) {
		state.markSemantic("session id is invalid")
		return
	}
	if _, versionErr := streamfield.OptionalNonnegativeInt(fields, "version"); versionErr != nil {
		state.markSemantic("session version is invalid")
		return
	}
	if cwd, present, cwdErr := streamfield.OptionalString(fields, "cwd", 4096); cwdErr != nil || (present && cwd == "") {
		state.markSemantic("session cwd is invalid")
		return
	}
	state.sessionID = id
	state.sessionSeen = true
}

func applyPiCurrentAgentStart(state *eventState) {
	if !state.sessionSeen || state.agentStarted || state.turnStarted {
		state.markSemantic("invalid agent_start lifecycle")
		return
	}
	state.agentStarted = true
}

func applyPiCurrentRetryStart(state *eventState) {
	if !state.agentEnded || state.retryPending {
		state.markSemantic("invalid auto_retry_start lifecycle")
		return
	}
	state.retryPending = true
}

func applyPiCurrentTurnStart(state *eventState) {
	if !state.agentStarted || (state.turnStarted && !state.turnEnded) {
		state.markSemantic("invalid turn_start lifecycle")
		return
	}
	if state.turnEnded {
		if state.extensionMessages && state.turnStopReason == stopReasonLength && !state.turnFailed {
			state.providerFail = state.stickyProviderFail
		}
		state.turnEnded = false
		state.turnStopReason = ""
		state.turnErrorMessage = ""
		state.currentLastMessage = answertext.Summary{}
		state.currentTurnText = answertext.Summary{}
		state.currentTurnMessageStart = 0
		state.currentTurnMessageEnd = 0
		state.lastMessageStopReason = ""
		state.lastMessageSeen = false
	}
	state.turnStarted = true
}

func applyPiCurrentMessageStart(state *eventState, fields map[string]providerjson.Value) {
	if !state.turnStarted || state.turnEnded || state.messageOpen {
		state.markSemantic("invalid message_start lifecycle")
		return
	}
	message, ok := fields["message"]
	if !ok {
		state.markSemantic("message_start message is missing")
		return
	}
	decoded, err := decodePiCurrentMessage(message, false)
	if err != nil {
		state.markSemantic("message_start message: " + err.Error())
		return
	}
	state.usage.Observe(decoded.usage)
	state.messageUsage = nil
	state.messageOpen = true
	state.interactive.observeMessage(decoded.role)
}

func applyPiCurrentMessageUpdate(state *eventState, fields map[string]providerjson.Value, value providerjson.Value) {
	if !state.turnStarted || state.turnEnded {
		state.markSemantic("invalid message_update lifecycle")
		return
	}
	event, ok := fields["assistantMessageEvent"]
	if !ok {
		state.markSemantic("message_update assistantMessageEvent is missing")
		return
	}
	eventFields, err := event.Object("type", "delta")
	if err != nil {
		state.markSemantic("message_update assistantMessageEvent is not an object")
		return
	}
	typeName, err := streamfield.RequiredString(eventFields, "type", 128)
	if err != nil {
		state.markSemantic("message_update assistantMessageEvent type is invalid")
		return
	}
	if typeName == "text_delta" {
		delta, ok := eventFields["delta"]
		if !ok {
			state.markSemantic("message_update text_delta is missing delta")
			return
		}
		if _, err := answertext.SummarizeString(delta); err != nil {
			state.markSemantic("message_update text_delta delta is not a string")
			return
		}
	}
	if usage := accounting.ParseCurrent(value); usage != nil {
		state.messageUsage = usage
		state.usage.Observe(usage)
	}
}

func applyPiCurrentMessageEnd(state *eventState, fields map[string]providerjson.Value) {
	if !state.turnStarted || state.turnEnded || !state.messageOpen {
		state.markSemantic("invalid message_end lifecycle")
		return
	}
	value, ok := fields["message"]
	if !ok {
		state.markSemantic("message_end message is missing")
		return
	}
	message, err := decodePiCurrentMessage(value, true)
	if err != nil {
		state.markSemantic("message_end message: " + err.Error())
		return
	}
	state.messageOpen = false
	if message.role != "assistant" {
		return
	}
	if message.errorMessage != "" {
		state.providerFail = true
	}
	if err := validateCompletedAssistantStopReason(message.stopReason); err != nil {
		state.markSemantic("message_end assistant stop reason: " + err.Error())
		return
	}
	if failedAssistantStopReason(message.stopReason) {
		state.providerFail = true
	}
	if message.usage != nil {
		state.usage.AppendCurrent(message.usage)
	} else if state.messageUsage != nil {
		state.usage.AppendCurrent(state.messageUsage)
	}
	state.messageUsage = nil
	state.currentLastMessage = message.text
	state.lastMessageSeen = true
	state.lastMessageStopReason = message.stopReason
}

func applyPiCurrentTurnEnd(state *eventState, fields map[string]providerjson.Value) {
	if !state.turnStarted || state.turnEnded || state.messageOpen {
		state.markSemantic("invalid turn_end lifecycle")
		return
	}
	value, ok := fields["message"]
	if !ok {
		state.markSemantic("turn_end message is missing")
		return
	}
	message, err := decodePiCurrentMessage(value, true)
	if err != nil {
		state.markSemantic("turn_end message: " + err.Error())
		return
	}
	if err := validatePiCurrentToolResults(fields); err != nil {
		state.markSemantic(err.Error())
		return
	}
	state.usage.Observe(message.usage)
	if err := state.validatePiCurrentTurnEndMessage(message); err != nil {
		state.markSemantic(err.Error())
		return
	}
	state.currentTurnText = message.text
	state.currentTurnMessageStart = value.Start
	state.currentTurnMessageEnd = value.End
	state.turnStopReason = message.stopReason
	state.turnErrorMessage = message.errorMessage
	state.turnEnded = true
	state.turnFailed = state.turnFailed || message.errorMessage != "" || (failedAssistantStopReason(message.stopReason) && message.stopReason != stopReasonLength)
	state.answerCut = state.answerCut || (message.stopReason == stopReasonLength && message.text.Nonblank())
	state.interactive.observeTurn(value, message)
}

func (state *eventState) validatePiCurrentTurnEndMessage(message piCurrentMessage) error {
	if message.role != "assistant" {
		return errors.New("turn_end message is not an assistant message")
	}
	if message.errorMessage != "" {
		state.providerFail = true
	}
	if err := validateCompletedAssistantStopReason(message.stopReason); err != nil {
		return errors.New("turn_end assistant stop reason: " + err.Error())
	}
	if failedAssistantStopReason(message.stopReason) {
		state.providerFail = true
	}
	if state.currentLastMessage.Seen() && !answertext.Equal(state.currentLastMessage, message.text) {
		return errors.New("turn_end assistant text conflicts with message_end")
	}
	if state.lastMessageStopReason != "" && state.lastMessageStopReason != message.stopReason {
		return errors.New("turn_end assistant stop reason conflicts with message_end")
	}
	return nil
}

func applyPiCurrentAgentEnd(state *eventState, fields map[string]providerjson.Value) {
	if !state.turnEnded || state.agentEnded {
		state.markSemantic("invalid agent_end lifecycle")
		return
	}
	value, ok := fields["messages"]
	if !ok {
		state.markSemantic("agent_end messages are missing")
		return
	}
	message, assistantError, err := decodePiCurrentFinalMessage(value)
	if err != nil {
		state.markSemantic("agent_end messages: " + err.Error())
		return
	}
	state.usage.Observe(message.usage)
	if message.errorMessage != "" || assistantError {
		state.providerFail = true
	}
	if state.turnStopReason != message.stopReason {
		state.markSemantic("agent_end assistant stop reason conflicts with turn_end")
		return
	}
	if !answertext.Equal(state.currentTurnText, message.text) {
		state.markSemantic("agent_end assistant text conflicts with turn_end")
		return
	}
	if state.requireAgentEndErrorMatch && state.turnErrorMessage != message.errorMessage {
		state.markSemantic("agent_end assistant error message conflicts with turn_end")
		return
	}
	if message.stopReason != "stop" {
		if failedAssistantStopReason(message.stopReason) {
			state.providerFail = true
			state.agentEnded = true
			return
		}
		state.markSemantic("agent_end final assistant stop reason is not stop")
		return
	}
	state.currentAgentText = message.text
	state.agentEnded = true
}

type piCurrentMessage struct {
	role         string
	text         answertext.Summary
	stopReason   string
	errorMessage string
	usage        *accounting.Totals
}

func decodePiCurrentMessage(value providerjson.Value, keepText bool) (piCurrentMessage, error) {
	fields, err := value.Object("role", "content", "stopReason", "errorMessage")
	if err != nil {
		return piCurrentMessage{}, errors.New("message is not an object")
	}
	role, err := streamfield.RequiredString(fields, "role", 128)
	if err != nil {
		return piCurrentMessage{}, errors.New("message role is missing or invalid")
	}
	content, ok := fields["content"]
	if !ok {
		return piCurrentMessage{}, errors.New("message content is missing")
	}
	text, err := answertext.Summarize(content, keepText && role == "assistant")
	if err != nil {
		return piCurrentMessage{}, err
	}
	stopReason := ""
	if raw, present := fields["stopReason"]; present {
		value, stringErr := raw.String(128)
		if stringErr != nil || value == "" {
			return piCurrentMessage{}, errors.New("message stopReason is invalid")
		}
		stopReason = value
	}
	errorMessage := ""
	if raw, present := fields["errorMessage"]; present && !providerjson.IsBoundedNull(raw) {
		value, stringErr := raw.String(picontract.MaxEventLineBytes)
		if stringErr != nil {
			return piCurrentMessage{}, errors.New("message errorMessage is invalid")
		}
		errorMessage = value
	}
	return piCurrentMessage{role: role, text: text, stopReason: stopReason, errorMessage: errorMessage, usage: accounting.ParseCurrent(value)}, nil
}

func decodePiCurrentFinalMessage(value providerjson.Value) (piCurrentMessage, bool, error) {
	if providerjson.IsBoundedNull(value) {
		return piCurrentMessage{}, false, errors.New("messages is not an array")
	}
	var result piCurrentMessage
	seenAssistant := false
	assistantError := false
	if err := value.Array(func(element providerjson.Value) error {
		message, err := decodePiCurrentMessage(element, true)
		if err != nil {
			return err
		}
		if message.role != "assistant" {
			return nil
		}
		if message.errorMessage != "" {
			assistantError = true
		}
		if err := validateCompletedAssistantStopReason(message.stopReason); err != nil {
			return err
		}
		seenAssistant = true
		result = message
		return nil
	}); err != nil {
		return piCurrentMessage{}, false, err
	}
	if !seenAssistant {
		return piCurrentMessage{}, false, errors.New("agent_end has no assistant message")
	}
	if assistantError && result.errorMessage == "" {
		result.errorMessage = "assistant error payload"
	}
	return result, assistantError, nil
}

func validatePiCurrentToolResults(fields map[string]providerjson.Value) error {
	value, ok := fields["toolResults"]
	if !ok || providerjson.IsBoundedNull(value) {
		return errors.New("turn_end toolResults is missing")
	}
	if err := value.Array(func(element providerjson.Value) error {
		if providerjson.IsBoundedNull(element) {
			return errors.New("turn_end toolResults contains a non-object")
		}
		_, err := element.Object()
		if err != nil {
			return errors.New("turn_end toolResults contains a non-object")
		}
		return nil
	}); err != nil {
		return errors.New("turn_end toolResults is not an array")
	}
	return nil
}
