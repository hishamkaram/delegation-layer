package interaction

import (
	"encoding/json"
	"errors"
	"io"
	"strings"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	answertext "github.com/hishamkaram/delegation-layer/internal/provider/codex/answer"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxidentity "github.com/hishamkaram/delegation-layer/internal/provider/codex/identity"
	cxoutcome "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/outcome"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func evaluateCurrentInteraction(v interactionInterpreter, input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	return evaluateCurrentInteractionAgainst(v, input, raw, out, v.Reference())
}

func evaluateCurrentInteractionAgainst(v interactionInterpreter, input predicate.Input, raw predicate.Evidence, out io.Writer, reference predicateref.PredicateRef) (taskinterpretation.Interpretation, error) {
	if !input.Seal.Predicate.Equal(reference) {
		return taskinterpretation.Interpretation{}, taskfault.ErrIdentityMismatch
	}
	if err := exitrecord.ValidateProviderExitRecord(&input.Seal); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if raw == nil || out == nil {
		return taskinterpretation.Interpretation{}, task.ErrEvidenceFault
	}
	p := &appServerProtocol{expected: input.ExpectedSession, phase: 1, requests: map[string]json.RawMessage{}, steering: map[string]bool{}, agentItems: make(map[string]bool), replay: true, revision: v.revision}
	readErr, semanticErr := readCurrentInteraction(raw, p)
	if readErr != nil {
		return taskinterpretation.Interpretation{}, readErr
	}
	if refusal := cxoutcome.SealRefusal(input.Seal); refusal != "" {
		result := cxoutcome.Rejected(refusal)
		result.Diagnostics = []outputdiagnostic.OutputDiagnostic{cxoutcome.Diagnostic(nil, refusal)}
		return result, nil
	}
	completeErr := p.Complete()
	if semanticErr == nil {
		semanticErr = completeErr
	}
	if semanticErr != nil {
		result := cxoutcome.Rejected(cxoutcome.Incomplete)
		result.Diagnostics = []outputdiagnostic.OutputDiagnostic{cxoutcome.Diagnostic(semanticErr, cxoutcome.Incomplete)}
		return currentInteractionRejection(result)
	}
	if !cxoutcome.IdentityMatches(input, p.threadID) {
		result := cxoutcome.Rejected(cxoutcome.Identity)
		result.Diagnostics = []outputdiagnostic.OutputDiagnostic{cxoutcome.Diagnostic(nil, cxoutcome.Identity)}
		return result, nil
	}
	if !p.finalSeen || !p.finalNonblank {
		result := cxoutcome.Rejected(cxoutcome.Empty)
		result.Diagnostics = []outputdiagnostic.OutputDiagnostic{cxoutcome.Diagnostic(nil, cxoutcome.Empty)}
		return result, nil
	}
	if _, err := answertext.CopyInteractive(raw, p.finalStart, p.finalEnd, io.Discard); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if _, err := answertext.CopyInteractive(raw, p.finalStart, p.finalEnd, out); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	return taskinterpretation.Interpretation{Verdict: task.VerdictCommitted, Session: &tasksession.SessionIdentity{Provider: cxcontract.Provider, ConversationID: p.threadID}}, nil
}

func currentInteractionRejection(result taskinterpretation.Interpretation) (taskinterpretation.Interpretation, error) {
	return result, nil
}

func (v interactionInterpreter) CanRecover(source predicateref.PredicateRef) bool {
	earlier, ok := v.revision.recoversFrom()
	return ok && source.Equal(earlier.Reference(v.mode))
}

// Target is the explicit predicate selected by recovery. The historical
// interactive registration remains replay-only because CanRecover is false.
func (v interactionInterpreter) Target() predicateref.PredicateRef { return v.Reference() }

func (v interactionInterpreter) Recover(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !v.CanRecover(input.Seal.Predicate) {
		return taskinterpretation.Interpretation{}, task.ErrIncompatiblePredicate
	}
	return evaluateCurrentInteractionAgainst(v, input, raw, out, input.Seal.Predicate)
}

// ReceiveRecord is the corrected app-server path. It parses selected JSON-RPC
// control fields from a callback-scoped record and retains only lifecycle
// state, request IDs, and the offset of the final root agent message.
func (p *appServerProtocol) ReceiveRecord(value providerjson.Value) (exectransport.InteractionUpdate, error) {
	fields, err := value.Object("id", "method", "params", "result", "error")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	methodValue, hasMethod := fields["method"]
	if hasMethod {
		method, methodErr := methodValue.String(streamfield.MaxItemTypeBytes)
		if methodErr != nil || method == "" {
			return exectransport.InteractionUpdate{}, errors.New("codex app-server method is not a nonempty string")
		}
		var nativeID []byte
		if idValue, ok := fields["id"]; ok {
			nativeID, err = idValue.Raw(cxcontract.MaxInteractionNativeID)
			if err != nil {
				return exectransport.InteractionUpdate{}, err
			}
		}
		return p.currentNotification(method, nativeID, fields, value)
	}
	return p.currentResponse(fields)
}

func (p *appServerProtocol) currentResponse(fields map[string]providerjson.Value) (exectransport.InteractionUpdate, error) {
	idValue, ok := fields["id"]
	if !ok {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	rawID, err := idValue.Raw(cxcontract.MaxInteractionNativeID)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	id, err := currentJSONIDString(rawID)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if strings.HasPrefix(id, "delegate-steer-") {
		return p.currentSteerResponse(id, fields)
	}
	if errorValue, exists := fields["error"]; exists {
		null, nullErr := currentValueIsNull(errorValue)
		if nullErr != nil {
			return exectransport.InteractionUpdate{}, nullErr
		}
		if !null {
			return exectransport.InteractionUpdate{}, errors.New("codex rejected interactive protocol setup")
		}
	}
	result, resultOK := fields["result"]
	switch id {
	case "delegate-init":
		return p.startThread()
	case "delegate-thread":
		if !resultOK {
			return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
		}
		return p.startTurnRecord(result)
	case "delegate-turn":
		if !resultOK {
			return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
		}
		return p.turnResponseRecord(result)
	default:
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
}

func (p *appServerProtocol) startTurnRecord(result providerjson.Value) (exectransport.InteractionUpdate, error) {
	if p.phase != 2 {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	fields, err := result.Object("thread")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	threadValue, ok := fields["thread"]
	if !ok {
		return exectransport.InteractionUpdate{}, taskfault.ErrIdentityMismatch
	}
	threadFields, err := threadValue.Object("id")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	threadID, err := streamfield.RequiredString(threadFields, "id", streamfield.MaxItemIDBytes)
	if err != nil {
		return exectransport.InteractionUpdate{}, taskfault.ErrIdentityMismatch
	}
	if !cxidentity.MatchesExpectation(p.expected, threadID) {
		return exectransport.InteractionUpdate{}, taskfault.ErrIdentityMismatch
	}
	p.threadID = threadID
	p.phase = 3
	if p.record != nil {
		if err = p.record(tasksession.SessionIdentity{Provider: cxcontract.Provider, ConversationID: p.threadID}); err != nil {
			return exectransport.InteractionUpdate{}, err
		}
	}
	params := map[string]any{"threadId": p.threadID, "input": appServerText(p.brief)}
	if effort := p.request.RequestedConfig.Effort; effort != "" && effort != "default" {
		params["effort"] = effort
	}
	frame, err := appServerFrame("delegate-turn", "turn/start", params)
	p.brief = ""
	return exectransport.InteractionUpdate{Outbound: [][]byte{frame}}, err
}

func (p *appServerProtocol) turnResponseRecord(result providerjson.Value) (exectransport.InteractionUpdate, error) {
	fields, err := result.Object("turn")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	turnValue, ok := fields["turn"]
	if !ok {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	turnFields, err := turnValue.Object("id")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	turnID, err := streamfield.RequiredString(turnFields, "id", streamfield.MaxItemIDBytes)
	if err != nil {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	return p.activateTurn(turnID)
}

func (p *appServerProtocol) currentNotification(method string, nativeID []byte, fields map[string]providerjson.Value, record providerjson.Value) (exectransport.InteractionUpdate, error) {
	if update, handled, err := p.classifyEnvelope(method, nativeID); handled {
		return update, err
	}
	switch method {
	case "turn/started":
		return p.currentTurnStarted(fields)
	case "turn/completed":
		return p.currentTurnCompleted(fields)
	case "item/completed":
		return exectransport.InteractionUpdate{}, p.currentItemCompleted(fields, record)
	case requestUserInputMethod:
		return p.currentRequestInput(nativeID, fields)
	case "serverRequest/resolved":
		return p.currentRequestResolved(fields)
	case "error":
		return exectransport.InteractionUpdate{}, p.currentError(fields)
	default:
		return p.unrecognizedMethod(method, nativeID, fields)
	}
}

// unrecognizedMethod applies the revision's treatment of a method this
// predicate does not interpret. An unrecognized request (it carries an id) is
// always denied. An unrecognized notification never changes lifecycle state:
// interactive-v2 faults on lifecycle namespaces, while later revisions ignore
// any structurally valid one, so added native metadata cannot end the session
// or stand in for the affirmative turn/completed record.
func (p *appServerProtocol) unrecognizedMethod(method string, nativeID []byte, fields map[string]providerjson.Value) (exectransport.InteractionUpdate, error) {
	if len(nativeID) > 0 {
		return denyAppServerRequest(json.RawMessage(nativeID))
	}
	if p.revision.ignoresUnidentifiedNotifications() {
		_, hasResult := fields["result"]
		_, hasError := fields["error"]
		if hasResult || hasError {
			return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
		}
		return exectransport.InteractionUpdate{}, nil
	}
	if strings.HasPrefix(method, "thread/") || strings.HasPrefix(method, "turn/") || strings.HasPrefix(method, "item/") || strings.HasPrefix(method, "serverRequest/") {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	return exectransport.InteractionUpdate{}, nil
}

func (p *appServerProtocol) currentTurnStarted(fields map[string]providerjson.Value) (exectransport.InteractionUpdate, error) {
	params, err := streamfield.Params(fields)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	selected, err := params.Object("threadId", "turn")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	threadID, err := streamfield.RequiredString(selected, "threadId", streamfield.MaxItemIDBytes)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if threadID != p.threadID {
		return exectransport.InteractionUpdate{}, nil
	}
	turnValue, ok := selected["turn"]
	if !ok {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	turnFields, err := turnValue.Object("id")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	turnID, err := streamfield.RequiredString(turnFields, "id", streamfield.MaxItemIDBytes)
	if err != nil {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	if p.completed {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionClosed
	}
	return p.activateTurn(turnID)
}

func (p *appServerProtocol) currentTurnCompleted(fields map[string]providerjson.Value) (exectransport.InteractionUpdate, error) {
	params, err := streamfield.Params(fields)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	selected, err := params.Object("threadId", "turn")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	threadID, err := streamfield.RequiredString(selected, "threadId", streamfield.MaxItemIDBytes)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if threadID != p.threadID {
		return exectransport.InteractionUpdate{}, nil
	}
	turnValue, ok := selected["turn"]
	if !ok {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	turnFields, err := turnValue.Object("id", "status", "error")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	turnID, err := streamfield.RequiredString(turnFields, "id", streamfield.MaxItemIDBytes)
	if err != nil {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	status, err := streamfield.RequiredString(turnFields, "status", streamfield.MaxItemTypeBytes)
	if err != nil {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	if p.turnID == "" || turnID != p.turnID || p.completed {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	failed, err := currentTurnFailedStatus(status, turnFields)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	p.completed = true
	p.failed = p.failed || failed
	return exectransport.InteractionUpdate{Done: true}, nil
}

func currentTurnFailedStatus(status string, fields map[string]providerjson.Value) (bool, error) {
	failed := status != "completed"
	if value, exists := fields["error"]; exists {
		null, err := currentValueIsNull(value)
		if err != nil {
			return false, err
		}
		failed = failed || !null
	}
	return failed, nil
}

func (p *appServerProtocol) currentItemCompleted(fields map[string]providerjson.Value, record providerjson.Value) error {
	params, err := streamfield.Params(fields)
	if err != nil {
		return err
	}
	selected, err := params.Object("threadId", "turnId", "item")
	if err != nil {
		return err
	}
	threadID, err := streamfield.RequiredString(selected, "threadId", streamfield.MaxItemIDBytes)
	if err != nil {
		return err
	}
	if threadID != p.threadID {
		return nil
	}
	turnID, err := streamfield.RequiredString(selected, "turnId", streamfield.MaxItemIDBytes)
	if err != nil {
		return err
	}
	if turnID != p.turnID || p.completed {
		return taskinteraction.ErrInteractionConflict
	}
	return p.currentCompletedAgentMessage(selected, record)
}

func (p *appServerProtocol) currentCompletedAgentMessage(selected map[string]providerjson.Value, record providerjson.Value) error {
	itemValue, ok := selected["item"]
	if !ok {
		return errors.New("codex app-server item is missing")
	}
	itemFields, err := itemValue.Object("type")
	if err != nil {
		return err
	}
	typeName, err := streamfield.RequiredString(itemFields, "type", streamfield.MaxItemTypeBytes)
	if err != nil {
		return err
	}
	if typeName != "agentMessage" {
		return nil
	}
	itemFields, err = itemValue.Object("type", "phase", "id")
	if err != nil {
		return err
	}
	phase := ""
	if phaseValue, exists := itemFields["phase"]; exists {
		phase, err = phaseValue.String(streamfield.MaxItemTypeBytes)
		if err != nil {
			return err
		}
	}
	if err = p.recordCurrentAgentItem(itemFields); err != nil {
		return err
	}
	if phase == "commentary" {
		return nil
	}
	itemFields, err = itemValue.Object("type", "phase", "text")
	if err != nil {
		return err
	}
	textValue, ok := itemFields["text"]
	if !ok {
		return errors.New("codex final agent message text is missing")
	}
	nonblank, err := textValue.Nonblank()
	if err != nil {
		return err
	}
	p.finalStart = record.Start
	p.finalEnd = record.End
	p.finalSeen = true
	p.finalNonblank = nonblank
	return nil
}

func (p *appServerProtocol) recordCurrentAgentItem(itemFields map[string]providerjson.Value) error {
	if idValue, exists := itemFields["id"]; exists {
		id, idErr := idValue.String(streamfield.MaxItemIDBytes)
		if idErr != nil || id == "" {
			return taskinteraction.ErrInteractionConflict
		}
		if len(p.agentItems) >= cxcontract.MaxTrackedItems {
			if _, known := p.agentItems[id]; !known {
				return taskinteraction.ErrInteractionRequest
			}
		}
		if p.agentItems[id] {
			return taskinteraction.ErrInteractionConflict
		}
		p.agentItems[id] = true
	}
	return nil
}

func (p *appServerProtocol) currentRequestInput(nativeID []byte, fields map[string]providerjson.Value) (exectransport.InteractionUpdate, error) {
	params, err := streamfield.Params(fields)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	selected, err := params.Object("threadId", "turnId", "isBlocking", "questions")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	threadID, err := streamfield.RequiredString(selected, "threadId", streamfield.MaxItemIDBytes)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if threadID != p.threadID {
		return denyAppServerRequest(json.RawMessage(nativeID))
	}
	turnID, err := streamfield.RequiredString(selected, "turnId", streamfield.MaxItemIDBytes)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if p.completed || turnID != p.turnID || len(nativeID) == 0 || len(p.requests) >= cxcontract.MaxTrackedItems {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	requestID := taskdigest.ComputeSHA256(nativeID)[:32]
	if _, exists := p.requests[requestID]; exists {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	blocking := false
	if blockingValue, exists := selected["isBlocking"]; exists {
		blocking, err = currentBool(blockingValue)
		if err != nil {
			return exectransport.InteractionUpdate{}, err
		}
	}
	questionsValue, ok := selected["questions"]
	if !ok {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	request := taskinteraction.InteractionRequest{ID: requestID, TurnID: p.turnID, Blocking: blocking}
	request.Questions, err = currentQuestions(questionsValue)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	p.requests[requestID] = json.RawMessage(nativeID)
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "request", Request: &request}}}, nil
}

func currentQuestions(value providerjson.Value) ([]taskinteraction.InteractionQuestion, error) {
	var questions []taskinteraction.InteractionQuestion
	err := value.Array(func(value providerjson.Value) error {
		if len(questions) >= cxcontract.MaxInteractionQuestions {
			return taskinteraction.ErrInteractionRequest
		}
		question, err := currentQuestion(value)
		if err != nil {
			return err
		}
		questions = append(questions, question)
		return nil
	})
	return questions, err
}

func currentQuestion(value providerjson.Value) (taskinteraction.InteractionQuestion, error) {
	fields, err := value.Object("id", "question", "isOther", "options")
	if err != nil {
		return taskinteraction.InteractionQuestion{}, err
	}
	id, err := streamfield.RequiredString(fields, "id", cxcontract.MaxInteractionQuestionID)
	if err != nil || id == "" {
		return taskinteraction.InteractionQuestion{}, taskinteraction.ErrInteractionRequest
	}
	text, err := streamfield.RequiredString(fields, "question", cxcontract.MaxInteractionQuestionText)
	if err != nil {
		return taskinteraction.InteractionQuestion{}, taskinteraction.ErrInteractionRequest
	}
	isOther := false
	if otherValue, exists := fields["isOther"]; exists {
		isOther, err = currentBool(otherValue)
		if err != nil {
			return taskinteraction.InteractionQuestion{}, taskinteraction.ErrInteractionRequest
		}
	}
	question := taskinteraction.InteractionQuestion{ID: id, Text: text, FreeText: isOther}
	if optionsValue, exists := fields["options"]; exists {
		question.Options, err = currentQuestionOptions(optionsValue)
		if err != nil {
			return taskinteraction.InteractionQuestion{}, err
		}
	}
	question.FreeText = question.FreeText || len(question.Options) == 0
	return question, nil
}

func currentQuestionOptions(value providerjson.Value) ([]string, error) {
	var options []string
	err := value.Array(func(value providerjson.Value) error {
		if len(options) >= cxcontract.MaxInteractionOptions {
			return taskinteraction.ErrInteractionRequest
		}
		fields, err := value.Object("label")
		if err != nil {
			return err
		}
		label, err := streamfield.RequiredString(fields, "label", cxcontract.MaxInteractionOptionLabel)
		if err != nil || label == "" {
			return taskinteraction.ErrInteractionRequest
		}
		options = append(options, label)
		return nil
	})
	return options, err
}

func (p *appServerProtocol) currentRequestResolved(fields map[string]providerjson.Value) (exectransport.InteractionUpdate, error) {
	params, err := streamfield.Params(fields)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	selected, err := params.Object("threadId", "requestId")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	threadID, err := streamfield.RequiredString(selected, "threadId", streamfield.MaxItemIDBytes)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if threadID != p.threadID {
		return exectransport.InteractionUpdate{}, nil
	}
	requestValue, ok := selected["requestId"]
	if !ok {
		return exectransport.InteractionUpdate{}, nil
	}
	nativeID, err := requestValue.Raw(cxcontract.MaxInteractionNativeID)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	requestID := taskdigest.ComputeSHA256(nativeID)[:32]
	if _, exists := p.requests[requestID]; !exists {
		return exectransport.InteractionUpdate{}, nil
	}
	delete(p.requests, requestID)
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "resolved", RequestID: requestID}}}, nil
}

func (p *appServerProtocol) currentError(fields map[string]providerjson.Value) error {
	params, err := streamfield.Params(fields)
	if err != nil {
		return err
	}
	selected, err := params.Object("threadId", "turnId", "willRetry", "error")
	if err != nil {
		return err
	}
	threadID, err := streamfield.RequiredString(selected, "threadId", streamfield.MaxItemIDBytes)
	if err != nil {
		return err
	}
	turnID, err := streamfield.RequiredString(selected, "turnId", streamfield.MaxItemIDBytes)
	if err != nil {
		return err
	}
	willRetryValue, retryOK := selected["willRetry"]
	errorValue, errorOK := selected["error"]
	if !retryOK || !errorOK {
		return task.ErrEvidenceFault
	}
	willRetry, err := currentBool(willRetryValue)
	if err != nil {
		return err
	}
	errorFields, err := errorValue.Object("message")
	if err != nil {
		return task.ErrEvidenceFault
	}
	if _, err = streamfield.RequiredString(errorFields, "message", cxcontract.MaxInteractionQuestionText); err != nil {
		return task.ErrEvidenceFault
	}
	if threadID != p.threadID {
		return nil
	}
	if turnID != p.turnID {
		return taskfault.ErrIdentityMismatch
	}
	p.failed = p.failed || !willRetry
	return nil
}

func (p *appServerProtocol) currentSteerResponse(id string, fields map[string]providerjson.Value) (exectransport.InteractionUpdate, error) {
	messageID := strings.TrimPrefix(id, "delegate-steer-")
	if p.replay {
		return exectransport.InteractionUpdate{}, recordid.ValidateTaskID(messageID)
	}
	if !p.steering[messageID] {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	delete(p.steering, messageID)
	delivery := taskinteraction.InteractionDelivery{MessageID: messageID, State: "acknowledged"}
	if errorValue, exists := fields["error"]; exists {
		null, err := currentValueIsNull(errorValue)
		if err != nil {
			return exectransport.InteractionUpdate{}, err
		}
		if !null {
			delivery.State = "rejected"
			delivery.Reason = "Codex rejected steering"
		}
	} else {
		resultValue, ok := fields["result"]
		if !ok {
			return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
		}
		resultFields, err := resultValue.Object("turnId")
		if err != nil {
			return exectransport.InteractionUpdate{}, err
		}
		turnID, err := streamfield.RequiredString(resultFields, "turnId", streamfield.MaxItemIDBytes)
		if err != nil || turnID != p.turnID {
			return exectransport.InteractionUpdate{}, taskfault.ErrIdentityMismatch
		}
	}
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "delivery", Delivery: &delivery}}}, nil
}

func currentJSONIDString(raw []byte) (string, error) {
	var id string
	if err := json.Unmarshal(raw, &id); err != nil || id == "" {
		return "", taskinteraction.ErrInteractionRequest
	}
	return id, nil
}

func currentBool(value providerjson.Value) (bool, error) {
	raw, err := value.Raw(32)
	if err != nil {
		return false, err
	}
	var decoded bool
	if err = json.Unmarshal(raw, &decoded); err != nil {
		return false, taskinteraction.ErrInteractionRequest
	}
	return decoded, nil
}

func currentValueIsNull(value providerjson.Value) (bool, error) {
	position := value.Start
	for position < value.End {
		var one [1]byte
		n, err := value.Reader.ReadAt(one[:], position)
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		if n == 0 {
			return false, io.ErrUnexpectedEOF
		}
		if !strings.ContainsRune(" \t\r\n", rune(one[0])) {
			return one[0] == 'n', nil
		}
		position++
	}
	return false, io.ErrUnexpectedEOF
}

func readCurrentInteraction(raw predicate.Evidence, protocol *appServerProtocol) (error, error) {
	var semanticErr error
	stdoutErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		var readErr error
		semanticErr, readErr = providerjson.ReadRecords(reader, func(value providerjson.Value, _ uint64) error {
			_, receiveErr := protocol.ReceiveRecord(value)
			if receiveErr != nil {
				return receiveErr
			}
			return nil
		})
		return readErr
	})
	stderrErr := raw.Read(predicate.Stderr, providerjson.DrainReader)
	return errors.Join(stdoutErr, stderrErr), semanticErr
}

var (
	_ exectransport.CurrentRecordInteractionProtocol = (*appServerProtocol)(nil)
	_ predicate.RecoveryInterpreter                  = interactionInterpreter{}
)
