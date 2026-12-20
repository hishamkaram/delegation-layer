package runstream

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	runevent "github.com/hishamkaram/delegation-layer/internal/provider/opencode/runstream/internal/event"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runusage"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

type eventState struct {
	current              bool
	sessionID            string
	sessionSeen          bool
	stepStarted          bool
	stepActive           bool
	terminal             bool
	allowPostTerminal    bool
	allowEmptyStepStart  bool
	currentStepTerminal  bool
	currentStepHadEvent  bool
	providerFail         bool
	semanticErr          error
	answer               []byte
	stepAnswer           []byte
	stepAnswerSeen       bool
	terminalAnswer       []byte
	terminalAnswerSeen   bool
	usage                []*runusage.Totals
	currentStepText      opencodeTextSummary
	currentTerminalText  opencodeTextSummary
	currentStepStart     int64
	currentTerminalStart int64
	currentTerminalEnd   int64
	currentUsagePresent  bool
	currentUsageReliable bool
}

func newEventState() eventState { return eventState{} }

func (s *eventState) markSemantic(reason string) {
	if s.semanticErr == nil {
		s.semanticErr = fmt.Errorf("invalid OpenCode JSONL evidence: %s", reason)
	}
}

func (s eventState) semanticFault() bool { return s.semanticErr != nil }

// parseStdout drains the complete stream while retaining only bounded parser
// state. Once a semantic fault is found, later bytes are still consumed so the
// execution core can close and seal the provider invocation deterministically.
func parseHistoricalStdout(reader io.Reader) (eventState, error) {
	state := newEventState()
	semanticErr, readErr := providerjson.ReadJSONL(reader, runevent.MaxLineBytes, func(line []byte) error {
		return processEventLine(&state, line)
	})
	if state.semanticErr == nil && semanticErr != nil {
		state.markSemantic(semanticErr.Error())
	}
	if readErr != nil {
		return state, fmt.Errorf("reading OpenCode stdout: %w", readErr)
	}
	return state, nil
}

func processEventLine(state *eventState, line []byte) error {
	if state.semanticErr != nil {
		return state.semanticErr
	}
	if !utf8.Valid(line) {
		state.markSemantic("event line is not valid UTF-8")
		return state.semanticErr
	}
	if len(bytes.TrimSpace(line)) == 0 {
		state.markSemantic("blank JSONL event line")
		return state.semanticErr
	}
	event, err := runevent.DecodeHistorical(line)
	if err != nil {
		state.markSemantic(err.Error())
		return state.semanticErr
	}
	applyEvent(state, event)
	return state.semanticErr
}

func applyEvent(state *eventState, event runevent.Historical) {
	if state.semanticErr != nil {
		return
	}
	if state.terminal {
		state.markSemantic("event follows terminal step_finish")
		return
	}
	sessionID, err := runevent.SessionID(event.Fields)
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	if state.sessionSeen && state.sessionID != sessionID {
		state.markSemantic("conflicting sessionID values")
		return
	}
	if !state.sessionSeen {
		state.sessionSeen = true
		state.sessionID = sessionID
	}
	switch event.Type {
	case runevent.StepStart:
		applyStepStart(state, event.Fields)
	case runevent.Text:
		applyText(state, event.Fields)
	case runevent.Reasoning:
		applyReasoning(state, event.Fields)
	case runevent.ToolUse:
		applyToolUse(state, event.Fields)
	case runevent.StepFinish:
		applyStepFinish(state, event.Fields)
	case runevent.Failure:
		applyError(state, event.Fields)
	default:
		state.markSemantic("unknown event type: " + event.Type)
	}
}

func applyStepStart(state *eventState, fields map[string]json.RawMessage) {
	if state.stepActive {
		state.markSemantic("duplicate step_start while a step is active")
		return
	}
	if state.stepStarted && state.terminal {
		state.markSemantic("step_start follows terminal result")
		return
	}
	if err := validatePart(fields, "step-start"); err != nil {
		state.markSemantic(err.Error())
		return
	}
	state.stepStarted = true
	state.stepActive = true
	state.stepAnswer = state.stepAnswer[:0]
	state.stepAnswerSeen = false
}

func applyText(state *eventState, fields map[string]json.RawMessage) {
	if !state.stepActive {
		state.markSemantic("text event is outside an active step")
		return
	}
	part, err := runevent.Object(fields, "part")
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	if partType, present := runevent.OptionalString(part, "type"); present && partType != "text" {
		state.markSemantic("text event part type is not text")
		return
	}
	text, err := runevent.String(part, "text")
	if err != nil {
		state.markSemantic("text event part.text is not a string")
		return
	}
	if len(state.answer)+len(text) > maxAnswerBytes {
		state.markSemantic("answer exceeds bounded size")
		return
	}
	state.answer = append(state.answer, text...)
	state.stepAnswer = append(state.stepAnswer, text...)
	state.stepAnswerSeen = true
}

func applyReasoning(state *eventState, fields map[string]json.RawMessage) {
	if !state.stepActive {
		state.markSemantic("reasoning event is outside an active step")
		return
	}
	part, err := runevent.Object(fields, "part")
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	if partType, present := runevent.OptionalString(part, "type"); present && partType != "reasoning" {
		state.markSemantic("reasoning event part type is not reasoning")
		return
	}
	if _, err = runevent.String(part, "text"); err != nil {
		state.markSemantic("reasoning event part.text is not a string")
	}
}

func applyToolUse(state *eventState, fields map[string]json.RawMessage) {
	if !state.stepActive {
		state.markSemantic("tool_use event is outside an active step")
		return
	}
	part, err := runevent.Object(fields, "part")
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	if partType, present := runevent.OptionalString(part, "type"); present && partType != "tool" {
		state.markSemantic("tool_use event part type is not tool")
		return
	}
	tool, toolErr := runevent.String(part, "tool")
	if toolErr != nil || strings.TrimSpace(tool) == "" {
		state.markSemantic("tool_use event tool is not a nonempty string")
		return
	}
	stateFields, err := runevent.Object(part, "state")
	if err != nil {
		state.markSemantic("tool_use event state is not an object")
		return
	}
	status, err := runevent.String(stateFields, "status")
	if err != nil {
		state.markSemantic("tool_use event state status is missing or invalid")
		return
	}
	switch status {
	case "completed":
		return
	case "error":
		// A failed tool call is provider evidence, but OpenCode can recover
		// by retrying the step. Validate its bounded diagnostic and let the
		// terminal step determine whether the overall task succeeded.
		if rawError, present := stateFields["error"]; present {
			var diagnostic string
			if err := json.Unmarshal(rawError, &diagnostic); err != nil || !utf8.ValidString(diagnostic) {
				state.markSemantic("tool_use error diagnostic is invalid")
			}
		}
	default:
		state.markSemantic("tool_use event state has unknown status")
	}
}

func applyStepFinish(state *eventState, fields map[string]json.RawMessage) {
	if !state.stepActive {
		state.markSemantic("step_finish is outside an active step")
		return
	}
	part, err := runevent.Object(fields, "part")
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	if partType, present := runevent.OptionalString(part, "type"); present && partType != "step-finish" {
		state.markSemantic("step_finish event part type is not step-finish")
		return
	}
	reason, err := runevent.String(part, "reason")
	if err != nil {
		state.markSemantic("step_finish reason is missing or not a string")
		return
	}
	if reason != "stop" && reason != "tool-calls" {
		state.markSemantic("step_finish has unknown reason")
		return
	}
	usage, err := runusage.ParseLegacy(part)
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	if usage != nil {
		appendUsage(state, usage)
	}
	state.stepActive = false
	if reason == "stop" {
		state.terminal = true
		state.terminalAnswer = append(state.terminalAnswer[:0], state.stepAnswer...)
		state.terminalAnswerSeen = state.stepAnswerSeen
	}
}

func appendUsage(state *eventState, usage *runusage.Totals) {
	if usage == nil {
		return
	}
	if len(state.usage) >= maxUsageRows {
		state.markSemantic(fmt.Sprintf("usage row bound exceeded (%d)", maxUsageRows))
		return
	}
	state.usage = append(state.usage, usage)
}

func applyError(state *eventState, fields map[string]json.RawMessage) {
	errorFields, err := runevent.Object(fields, "error")
	if err != nil {
		state.markSemantic("error event error is not an object")
		return
	}
	if name, err := runevent.String(errorFields, "name"); err != nil || strings.TrimSpace(name) == "" {
		state.markSemantic("error event name is not a nonempty string")
		return
	}
	state.providerFail = true
}

func validatePart(fields map[string]json.RawMessage, expectedType string) error {
	part, err := runevent.Object(fields, "part")
	if err != nil {
		return err
	}
	if partType, present := runevent.OptionalString(part, "type"); present && partType != expectedType {
		return fmt.Errorf("part type is not %s", expectedType)
	}
	return nil
}
