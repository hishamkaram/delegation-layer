package stream

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	cllegacy "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/legacywire"
	clwire "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/wire"
	cldelivery "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/internal/delivery"
	clquestion "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/internal/question"
	clpolicyversion "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/policy"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const (
	claudeInteractionInitialize = "delegate-initialize"
	questionTool                = "AskUserQuestion"
)

var _ exectransport.CurrentRecordInteractionProtocol = (*claudeInteraction)(nil)

type claudePendingQuestion struct {
	nativeID  string
	toolUseID string
	messageID string
	input     map[string]json.RawMessage
	questions []taskinteraction.InteractionQuestion
}

type claudeInteraction struct {
	provider      string
	turnID        string
	expected      string
	record        func(tasksession.SessionIdentity) error
	state         eventState
	started       bool
	initialized   bool
	finished      bool
	brief         string
	sessionState  string
	resultSeen    bool
	failed        bool
	pending       map[string]claudePendingQuestion
	agents        map[string]bool
	recordCapture bool
	// sealed marks replay, which has no input to close.
	sealed     bool
	deliveries cldelivery.Tracker
}

// NewInteraction binds live capture and completion to the same admitted revision.
func NewInteraction(request taskspec.TaskRecord, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error, reference predicateref.PredicateRef) (exectransport.InteractionProtocol, error) {
	return newClaudeInteractionWithCapture(clcontract.Provider, request, expected, record, !reference.Equal(clcontract.HistoricalInteractionReference(request.Mode)), clpolicyversion.Interaction(request.Mode, reference))
}

// NewGuidanceInteraction binds live capture and completion to the guidance
// policy for the adapter named by reference, whose contract embeds
// GuidanceInteractionContract. Session ownership stays with that adapter.
func NewGuidanceInteraction(request taskspec.TaskRecord, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error, reference predicateref.PredicateRef) (exectransport.InteractionProtocol, error) {
	return newClaudeInteractionWithCapture(reference.Adapter, request, expected, record, true, clpolicyversion.Guidance)
}

func newClaudeInteraction(request taskspec.TaskRecord, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
	return newClaudeInteractionWithCapture(clcontract.Provider, request, expected, record, true, clpolicyversion.Single)
}

// newClaudeInteractionWithCapture binds the live protocol to the completion
// policy of the admitted interactive predicate revision and to its adapter.
func newClaudeInteractionWithCapture(provider string, request taskspec.TaskRecord, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error, recordCapture bool, completion clpolicyversion.Completion) (exectransport.InteractionProtocol, error) {
	id, err := clidentity.ExpectedSessionID(request.RootID, request.TaskID, expected)
	if err != nil {
		return nil, err
	}
	state := eventState{mode: request.Mode, current: recordCapture, attribution: newCompletionAttribution(completion)}
	return &claudeInteraction{provider: provider, turnID: request.TaskID, expected: id, record: record, state: state, pending: map[string]claudePendingQuestion{}, agents: map[string]bool{}, recordCapture: recordCapture}, nil
}

func (p *claudeInteraction) UseRecordCapture() bool { return p.recordCapture }

func (p *claudeInteraction) Start(brief []byte) ([][]byte, error) {
	if p.started || !utf8.Valid(brief) || len(brief) == 0 {
		return nil, taskinteraction.ErrInteractionRequest
	}
	p.started = true
	p.brief = string(brief)
	frame, err := json.Marshal(map[string]any{"type": "control_request", "request_id": claudeInteractionInitialize, "request": map[string]string{"subtype": "initialize"}})
	return [][]byte{frame}, err
}

func (p *claudeInteraction) Receive(line []byte) (exectransport.InteractionUpdate, error) {
	if !utf8.Valid(line) {
		return exectransport.InteractionUpdate{}, task.ErrEvidenceFault
	}
	event, err := cllegacy.Decode(line)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	switch event.TypeName {
	case "control_response":
		return p.initializeResponse(line)
	case "control_request":
		return p.controlRequest(line)
	case "control_cancel_request":
		return p.cancelRequest(event.Fields)
	default:
		return p.observeEvent(event)
	}
}

// ReceiveRecord consumes one callback-scoped Claude record without retaining
// the record bytes. It is the current interactive protocol path; Receive
// remains the historical line/framing compatibility path.
func (p *claudeInteraction) ReceiveRecord(value providerjson.Value) (exectransport.InteractionUpdate, error) {
	event, err := p.state.attribution.decodeEvent(value)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	switch event.TypeName {
	case "control_response":
		return p.controlResponseRecord(event.Fields)
	case "control_request":
		return p.controlRequestRecord(event.Fields)
	case "control_cancel_request":
		return p.cancelRequestRecord(event.Fields)
	default:
		return p.observeCurrentEvent(event)
	}
}

// controlResponseRecord accepts the answers to Delegate's own requests. With
// guidance, Claude also prints every reply that Delegate wrote; such an echo
// names a request of Claude's and changes nothing.
func (p *claudeInteraction) controlResponseRecord(fields map[string]providerjson.Value) (exectransport.InteractionUpdate, error) {
	response, ok := fields["response"]
	if !ok {
		return exectransport.InteractionUpdate{}, errors.New("claude interactive response is missing")
	}
	responseFields, err := response.Object("request_id", "subtype", "response")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	requestID, err := streamfield.RequiredText(responseFields, "request_id", 256)
	switch {
	case err != nil:
		return exectransport.InteractionUpdate{}, errors.New("claude rejected interactive initialization")
	case requestID == claudeInteractionInitialize:
		return p.initializeResponseRecord(responseFields)
	case !p.initialized || !p.state.attribution.acceptsGuidance():
		return exectransport.InteractionUpdate{}, errors.New("claude rejected interactive initialization")
	case !cldelivery.IsOrder(requestID):
		return exectransport.InteractionUpdate{}, nil
	}
	p.deliveries.Answer(requestID)
	update := exectransport.InteractionUpdate{}
	return update, p.closeWhenSettled(&update)
}

func (p *claudeInteraction) initializeResponseRecord(responseFields map[string]providerjson.Value) (exectransport.InteractionUpdate, error) {
	subtype, err := streamfield.RequiredText(responseFields, "subtype", 64)
	if err != nil || subtype != "success" || p.initialized {
		return exectransport.InteractionUpdate{}, errors.New("claude rejected interactive initialization")
	}
	if responseValue, present := responseFields["response"]; present {
		if _, objectErr := responseValue.Object(); objectErr != nil {
			return exectransport.InteractionUpdate{}, objectErr
		}
	}
	p.initialized = true
	frame, err := json.Marshal(map[string]any{"type": "user", "session_id": p.expected, "parent_tool_use_id": nil, "message": map[string]string{"role": "user", "content": p.brief}})
	p.brief = ""
	return exectransport.InteractionUpdate{Outbound: [][]byte{frame}}, err
}

func (p *claudeInteraction) controlRequestRecord(fields map[string]providerjson.Value) (exectransport.InteractionUpdate, error) {
	nativeID, err := streamfield.RequiredText(fields, "request_id", 256)
	if err != nil {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	request, ok := fields["request"]
	if !ok {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	requestFields, err := request.Object("subtype", "tool_name", "agent_id", "tool_use_id", "input")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	subtype, _, subtypeErr := streamfield.OptionalString(requestFields, "subtype", 128)
	toolName, _, toolErr := streamfield.OptionalString(requestFields, "tool_name", 256)
	agentID, _, agentErr := streamfield.OptionalString(requestFields, "agent_id", 256)
	if subtypeErr != nil || toolErr != nil || agentErr != nil || subtype != "can_use_tool" || toolName != questionTool || agentID != "" || p.state.init.noQuestions {
		frame, frameErr := claudeControlReply(nativeID, map[string]string{"behavior": "deny", "message": "Delegate clarification replies do not grant tool permissions or answer nested agent requests"})
		return exectransport.InteractionUpdate{Outbound: [][]byte{frame}}, frameErr
	}
	toolUseID, err := streamfield.RequiredText(requestFields, "tool_use_id", 256)
	if err != nil {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	input, ok := requestFields["input"]
	if !ok {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	return p.questionRequestValue(nativeID, toolUseID, input)
}

func (p *claudeInteraction) cancelRequestRecord(fields map[string]providerjson.Value) (exectransport.InteractionUpdate, error) {
	nativeID, err := streamfield.RequiredText(fields, "request_id", 256)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	return p.cancelNativeQuestion(nativeID), nil
}

func (p *claudeInteraction) cancelNativeQuestion(nativeID string) exectransport.InteractionUpdate {
	id := taskdigest.ComputeSHA256([]byte(nativeID))[:32]
	if _, exists := p.pending[id]; !exists {
		return exectransport.InteractionUpdate{}
	}
	delete(p.pending, id)
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "resolved", RequestID: id}}}
}

func (p *claudeInteraction) questionRequestValue(nativeID, toolUseID string, input providerjson.Value) (exectransport.InteractionUpdate, error) {
	id, questionsValue, err := p.prepareQuestionRequest(nativeID, toolUseID, input)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	pending := claudePendingQuestion{nativeID: nativeID, toolUseID: toolUseID, input: map[string]json.RawMessage{}}
	rawInput, err := input.Raw(clcontract.MaxInteractionInputBytes)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if err = json.Unmarshal(rawInput, &pending.input); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if pending.questions, err = clquestion.Decode(questionsValue); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	p.pending[id] = pending
	request := taskinteraction.InteractionRequest{ID: id, TurnID: p.turnID, Blocking: true, Questions: pending.questions}
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "request", Request: &request}}}, nil
}

func (p *claudeInteraction) prepareQuestionRequest(nativeID, toolUseID string, input providerjson.Value) (string, providerjson.Value, error) {
	if !p.state.initSeen || p.finished || len(p.pending) >= 1024 {
		return "", providerjson.Value{}, taskinteraction.ErrInteractionUnavailable
	}
	id := taskdigest.ComputeSHA256([]byte(nativeID))[:32]
	if _, exists := p.pending[id]; exists {
		return "", providerjson.Value{}, taskinteraction.ErrInteractionConflict
	}
	if toolUseID == "" {
		return "", providerjson.Value{}, taskinteraction.ErrInteractionRequest
	}
	inputFields, err := input.Object("questions")
	if err != nil {
		return "", providerjson.Value{}, err
	}
	questionsValue, ok := inputFields["questions"]
	if !ok || providerjson.IsBoundedNull(questionsValue) {
		return "", providerjson.Value{}, taskinteraction.ErrInteractionRequest
	}
	return id, questionsValue, nil
}

func (p *claudeInteraction) observeCurrentEvent(event clwire.Event) (exectransport.InteractionUpdate, error) {
	wasInitialized := p.state.initSeen
	if err := p.applyCurrentObservedEvent(event); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if p.state.semanticErr != nil {
		return exectransport.InteractionUpdate{}, p.state.semanticErr
	}
	return p.finishCurrentObservedEvent(event, wasInitialized)
}

func (p *claudeInteraction) applyCurrentObservedEvent(event clwire.Event) error {
	if p.state.attribution != nil {
		return p.applyAttributedObservedEvent(event)
	}
	if p.finished && (event.TypeName == "result" || event.TypeName == "assistant" || event.TypeName == "user") {
		return taskinteraction.ErrInteractionClosed
	}
	if event.TypeName == "system" {
		return p.applyCurrentSystemEvent(event)
	}
	// A background agent may wake the root with another result. The
	// interaction state machine deliberately allows that one transition,
	// while preserving any earlier provider failure.
	if event.TypeName == "result" {
		p.state.resultSeen = false
	}
	applyClaudeCurrentEvent(&p.state, event)
	return p.state.semanticErr
}

// applyAttributedObservedEvent delegates completion semantics to the canonical
// reducer; provider-native follow-ups after input closure remain evidence for
// the reducer instead of a closed-channel fault.
func (p *claudeInteraction) applyAttributedObservedEvent(event clwire.Event) error {
	// The unscoped revision keeps its edge rule for repeated init before the
	// principal result; the scoped policy decides it at the canonical router.
	if event.TypeName == "system" && !p.state.resultSeen && !p.state.attribution.scoped {
		return p.applyCurrentSystemEvent(event)
	}
	applyClaudeCompletionEvent(&p.state, event)
	return p.state.semanticErr
}

func (p *claudeInteraction) applyCurrentSystemEvent(event clwire.Event) error {
	subtype, present, err := streamfield.OptionalString(event.Fields, "subtype", 128)
	if err != nil || !present || subtype != "init" || !p.state.initSeen {
		applyClaudeCurrentEvent(&p.state, event)
		return p.state.semanticErr
	}
	state := p.state
	state.initSeen = false
	state.resultSeen = false
	applyClaudeCurrentEvent(&state, event)
	if state.semanticErr != nil || p.finished || !sameClaudeInit(state.init, p.state.init) {
		p.state.markSemantic("system/init changed or followed completion")
		return p.state.semanticErr
	}
	p.state.init = state.init
	p.state.observedSessionID = state.observedSessionID
	p.state.semanticErr = state.semanticErr
	return nil
}

func (p *claudeInteraction) finishCurrentObservedEvent(event clwire.Event, wasInitialized bool) (exectransport.InteractionUpdate, error) {
	update := exectransport.InteractionUpdate{}
	if !wasInitialized && p.state.initSeen {
		ready, err := p.readyEvent()
		if err != nil {
			return update, err
		}
		update.Events = append(update.Events, ready)
	}
	// Only a root tool_result can answer a root question; a nested agent's
	// tool_use_id is its own and may collide with the root's.
	if event.Echo != nil {
		update.Events = append(update.Events, p.deliveries.Read(event.Echo.ID)...)
	} else if event.TypeName == "user" && !p.state.attribution.excludesNestedMessage(event) {
		events, err := p.resolveCurrentToolResults(event.Fields)
		if err != nil {
			return update, err
		}
		update.Events = append(update.Events, events...)
	}
	// A leading acknowledgement is a result record but not the principal; only
	// an accepted principal makes the interaction's result state current.
	if event.TypeName == "result" && p.state.resultSeen {
		receipt := p.state.attribution.takeReceipt()
		if !receipt.unanswered {
			p.recordResult()
		}
		update.Events = append(update.Events, p.deliveries.Read(receipt.read...)...)
		update.Events = append(update.Events, p.deliveries.Blocked(receipt.blocked...)...)
	}
	if event.TypeName == "system" {
		if err := p.trackCurrentSystem(event.Fields); err != nil {
			return update, err
		}
	}
	return update, p.closeWhenSettled(&update)
}

// closeWhenSettled ends input once the turn is settled and Claude has queued
// every message sent to it. Until then it asks for proof of that order; the
// answer brings the protocol back here, so a dropped message cannot hold it.
func (p *claudeInteraction) closeWhenSettled(update *exectransport.InteractionUpdate) error {
	if !p.isFinished() || (p.sealed && p.state.attribution.acceptsGuidance()) {
		return nil
	}
	if !p.deliveries.Confirmed() {
		frame, err := p.deliveries.OrderRequest()
		if err == nil && frame != nil {
			update.Outbound = append(update.Outbound, frame)
		}
		return err
	}
	p.finished = true
	update.Done = true
	return nil
}

func (p *claudeInteraction) initializeResponse(line []byte) (exectransport.InteractionUpdate, error) {
	var envelope struct {
		Response struct {
			RequestID string `json:"request_id"`
			Subtype   string `json:"subtype"`
		} `json:"response"`
	}
	if err := json.Unmarshal(line, &envelope); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if envelope.Response.RequestID != claudeInteractionInitialize || envelope.Response.Subtype != "success" || p.initialized {
		return exectransport.InteractionUpdate{}, errors.New("claude rejected interactive initialization")
	}
	p.initialized = true
	frame, err := json.Marshal(map[string]any{"type": "user", "session_id": p.expected, "parent_tool_use_id": nil, "message": map[string]string{"role": "user", "content": p.brief}})
	p.brief = ""
	return exectransport.InteractionUpdate{Outbound: [][]byte{frame}}, err
}

func (p *claudeInteraction) observeEvent(event cllegacy.Event) (exectransport.InteractionUpdate, error) {
	wasInitialized := p.state.initSeen
	if p.finished && (event.TypeName == "result" || event.TypeName == "assistant" || event.TypeName == "user") {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionClosed
	}
	// A native background agent can keep the same input turn alive beyond an
	// intermediate result. Retain the latest result without inventing user turns.
	p.state.resultSeen = false
	p.applyEvent(event)
	if p.state.semanticErr != nil {
		return exectransport.InteractionUpdate{}, p.state.semanticErr
	}
	update := exectransport.InteractionUpdate{}
	if !wasInitialized && p.state.initSeen {
		ready, err := p.readyEvent()
		if err != nil {
			return update, err
		}
		update.Events = append(update.Events, ready)
	}
	if event.TypeName == "user" {
		events, err := p.resolveToolResults(event.Fields)
		if err != nil {
			return update, err
		}
		update.Events = append(update.Events, events...)
	}
	if event.TypeName == "result" {
		p.recordResult()
	}
	if event.TypeName == "system" {
		if err := p.trackSystem(event.Fields); err != nil {
			return update, err
		}
	}
	if p.isFinished() {
		p.finished = true
		update.Done = true
	}
	return update, nil
}

func (p *claudeInteraction) applyEvent(event cllegacy.Event) {
	subtype, _, _ := cllegacy.ReadOptionalString(event.Fields, "subtype")
	if event.TypeName != "system" || subtype != "init" || !p.state.initSeen {
		applyEvent(&p.state, event)
		return
	}
	// Claude repeats system/init when background work wakes the same session.
	// Validate the new envelope without publishing another ready event or
	// resetting the original session, pending questions, or failure evidence.
	state := p.state
	state.initSeen = false
	applyEvent(&state, event)
	if p.finished || state.init.cwd != p.state.init.cwd {
		state.markSemantic("system/init changed or followed completion")
	}
	p.state.semanticErr = state.semanticErr
}

func (p *claudeInteraction) trackSystem(fields map[string]json.RawMessage) error {
	subtype, _, valid := cllegacy.ReadOptionalString(fields, "subtype")
	if !valid {
		return task.ErrEvidenceFault
	}
	switch subtype {
	case "session_state_changed":
		state, err := cllegacy.RequiredString(fields, "state")
		if err != nil {
			return err
		}
		if state != "idle" && state != "running" && state != "requires_action" {
			return task.ErrEvidenceFault
		}
		p.sessionState = state
	case "task_started":
		return p.trackAgentStart(fields)
	case "task_notification":
		id, err := cllegacy.RequiredString(fields, "task_id")
		if err != nil {
			return err
		}
		p.settleAgent(id)
	case "task_updated":
		return p.trackTaskUpdate(fields)
	}
	return nil
}

func (p *claudeInteraction) trackTaskUpdate(fields map[string]json.RawMessage) error {
	var patch struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(fields["patch"], &patch); err != nil {
		return err
	}
	if patch.Status == "completed" || patch.Status == "failed" || patch.Status == "stopped" {
		id, err := cllegacy.RequiredString(fields, "task_id")
		if err != nil {
			return err
		}
		p.settleAgent(id)
	}
	return nil
}

func claudeControlReply(id string, response any) ([]byte, error) {
	return json.Marshal(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": id, "response": response}})
}

func (p *claudeInteraction) controlRequest(line []byte) (exectransport.InteractionUpdate, error) {
	var envelope struct {
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype   string          `json:"subtype"`
			ToolName  string          `json:"tool_name"`
			AgentID   string          `json:"agent_id"`
			ToolUseID string          `json:"tool_use_id"`
			Input     json.RawMessage `json:"input"`
		} `json:"request"`
	}
	if err := json.Unmarshal(line, &envelope); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if envelope.RequestID == "" {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	if envelope.Request.Subtype != "can_use_tool" || envelope.Request.ToolName != "AskUserQuestion" || envelope.Request.AgentID != "" {
		frame, err := claudeControlReply(envelope.RequestID, map[string]string{"behavior": "deny", "message": "Delegate clarification replies do not grant tool permissions or answer nested agent requests"})
		return exectransport.InteractionUpdate{Outbound: [][]byte{frame}}, err
	}
	return p.questionRequest(envelope.RequestID, envelope.Request.ToolUseID, envelope.Request.Input)
}

func (p *claudeInteraction) questionRequest(nativeID, toolUseID string, input json.RawMessage) (exectransport.InteractionUpdate, error) {
	if !p.state.initSeen || p.finished || len(p.pending) >= 1024 {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionUnavailable
	}
	id := taskdigest.ComputeSHA256([]byte(nativeID))[:32]
	if _, exists := p.pending[id]; exists {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	fields, questions, err := clquestion.DecodeLegacy(input, toolUseID)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	pending := claudePendingQuestion{nativeID: nativeID, toolUseID: toolUseID, input: fields, questions: questions}
	p.pending[id] = pending
	request := taskinteraction.InteractionRequest{ID: id, TurnID: p.turnID, Blocking: true, Questions: pending.questions}
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "request", Request: &request}}}, nil
}

func (p *claudeInteraction) cancelRequest(fields map[string]json.RawMessage) (exectransport.InteractionUpdate, error) {
	nativeID, err := cllegacy.RequiredString(fields, "request_id")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	id := taskdigest.ComputeSHA256([]byte(nativeID))[:32]
	if _, exists := p.pending[id]; !exists {
		return exectransport.InteractionUpdate{}, nil
	}
	delete(p.pending, id)
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "resolved", RequestID: id}}}, nil
}

func (p *claudeInteraction) Encode(message taskinteraction.InteractionMessage) ([]byte, error) {
	steer := message.Kind == "steer" && p.state.attribution.acceptsGuidance()
	if message.Kind != "reply" && !steer {
		return nil, taskinteraction.ErrInteractionUnavailable
	}
	if p.finished || message.TurnID != p.turnID {
		return nil, taskinteraction.ErrInteractionClosed
	}
	if steer {
		return p.deliveries.Send(message, p.expected)
	}
	pending, exists := p.pending[message.RequestID]
	if !exists {
		return nil, taskinteraction.ErrInteractionRequest
	}
	answers := map[string]string{}
	for _, question := range pending.questions {
		answers[question.Text] = strings.Join(message.Answers[question.ID], ", ")
	}
	encoded, err := json.Marshal(answers)
	if err != nil {
		return nil, err
	}
	pending.input["answers"] = encoded
	pending.messageID = message.ID
	p.pending[message.RequestID] = pending
	return claudeControlReply(pending.nativeID, map[string]any{"behavior": "allow", "updatedInput": pending.input})
}

// Complete reports end-of-stream success. Input closure (finished) is sticky.
// The frozen revisions accept it as the end-of-stream rule; the scoped
// revision may reopen after closure for provider-native follow-ups, so it also
// requires the current settlement: an idle session with no unsettled tracked
// agent, question, cycle, or batch. Under the guidance revision that settlement
// is the whole rule: input may end before the last order answer arrives.
func (p *claudeInteraction) Complete() error {
	if p.state.attribution.acceptsGuidance() {
		if !p.isFinished() || p.failed || p.state.semanticErr != nil {
			return task.ErrEvidenceFault
		}
		return nil
	}
	if !p.finished || !p.resultSeen || p.failed || p.state.semanticErr != nil {
		return task.ErrEvidenceFault
	}
	if p.state.attribution.requiresIdleEndOfStream() && !p.isFinished() {
		return task.ErrEvidenceFault
	}
	return nil
}
