package interaction

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/accounting"
	cxargs "github.com/hishamkaram/delegation-layer/internal/provider/codex/arguments"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxidentity "github.com/hishamkaram/delegation-layer/internal/provider/codex/identity"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/interaction/guidance"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/interaction/turnanswers"
	cxoutcome "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/outcome"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/settings"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type appServerEnvelope struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

type appServerProtocol struct {
	request        taskspec.TaskRecord
	expected       tasksession.SessionExpectation
	record         func(tasksession.SessionIdentity) error
	brief          string
	phase          int
	threadID       string
	turnID         string
	completed      bool
	failed         bool
	signInRejected bool
	replay         bool
	final          string // interactive-v1 only; later revisions use answers
	answers        turnanswers.Selection
	line           uint64 // of the record being replayed; live capture has none
	usage          accounting.Turn
	requests       map[string]json.RawMessage
	steering       map[string]bool   // revisions before Current
	guidance       *guidance.Tracker // Current
	agentItems     map[string]bool
	revision       Revision
	startedIn      func(reported string) bool
}

func newReplayProtocol(expected tasksession.SessionExpectation, revision Revision) *appServerProtocol {
	return &appServerProtocol{
		expected: expected, phase: 1, replay: true, revision: revision,
		requests: map[string]json.RawMessage{}, steering: map[string]bool{}, agentItems: map[string]bool{}, guidance: guidance.NewReplay(),
	}
}

// NewProtocol returns the live protocol for a task. startedIn reports whether
// the directory Codex names after setup is the task directory.
func NewProtocol(request taskspec.TaskRecord, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error, revision Revision, startedIn func(reported string) bool) (exectransport.InteractionProtocol, error) {
	if startedIn == nil {
		return nil, task.ErrInvariantFault
	}
	if expected.Required && !cxcontract.ValidThreadID(expected.ID) {
		return nil, taskfault.ErrIdentityMismatch
	}
	if !expected.Required && expected.ID != "" {
		return nil, taskfault.ErrIdentityMismatch
	}
	return &appServerProtocol{
		request: request, expected: expected, record: record, revision: revision, startedIn: startedIn,
		requests: map[string]json.RawMessage{}, steering: map[string]bool{}, agentItems: map[string]bool{}, guidance: guidance.New(),
	}, nil
}

func (p *appServerProtocol) UseRecordCapture() bool { return p.revision.UsesRecordCapture() }

func appServerFrame(id, method string, params any) ([]byte, error) {
	return json.Marshal(struct {
		ID     string `json:"id"`
		Method string `json:"method"`
		Params any    `json:"params"`
	}{id, method, params})
}

func (p *appServerProtocol) Start(brief []byte) ([][]byte, error) {
	if p.phase != 0 || len(brief) == 0 || !utf8.Valid(brief) {
		return nil, taskinteraction.ErrInteractionRequest
	}
	p.brief = string(brief)
	p.phase = 1
	frame, err := appServerFrame("delegate-init", "initialize", map[string]any{"clientInfo": map[string]string{"name": "delegation-layer", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}})
	return [][]byte{frame}, err
}

func (p *appServerProtocol) Receive(line []byte) (exectransport.InteractionUpdate, error) {
	if !utf8.Valid(line) {
		return exectransport.InteractionUpdate{}, task.ErrEvidenceFault
	}
	if err := controlrecord.ValidateJSONStructure(line); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	var envelope appServerEnvelope
	if err := json.Unmarshal(line, &envelope); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if envelope.Method != "" {
		return p.notification(envelope)
	}
	return p.response(envelope)
}

func (p *appServerProtocol) response(envelope appServerEnvelope) (exectransport.InteractionUpdate, error) {
	var id string
	if err := json.Unmarshal(envelope.ID, &id); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if strings.HasPrefix(id, steerRequestPrefix) {
		return p.steerResponse(id, envelope)
	}
	if len(envelope.Error) > 0 && string(envelope.Error) != "null" {
		return exectransport.InteractionUpdate{}, errors.New("codex rejected interactive protocol setup")
	}
	switch id {
	case "delegate-init":
		return p.startThread()
	case "delegate-thread":
		return p.startTurn(envelope.Result)
	case "delegate-turn":
		return p.turnResponse(envelope.Result)
	default:
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
}

func (p *appServerProtocol) startThread() (exectransport.InteractionUpdate, error) {
	if p.phase != 1 {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	p.phase = 2
	// Naming cwd on a writable thread/start makes Codex save the project as trusted
	// in the user's config. A fresh thread uses the directory Codex was started in,
	// which submitBrief confirms.
	params := map[string]any{"approvalPolicy": "never", "sandbox": cxargs.NativeSandboxMode(p.request.Mode)}
	if p.request.RequestedConfig.Model != "" {
		params["model"] = p.request.RequestedConfig.Model
	}
	if effort := cxargs.NativeEffort(p.request.RequestedConfig.Effort); effort != "" && p.revision.matchesExec() {
		params["config"] = map[string]string{"model_reasoning_effort": effort}
	}
	method := "thread/start"
	if p.expected.Required {
		method = "thread/resume"
		params["threadId"] = p.expected.ID
		// Without cwd, Codex resumes in the directory saved with the thread.
		params["cwd"] = p.request.CanonicalCwd
	}
	frame, err := appServerFrame("delegate-thread", method, params)
	return exectransport.InteractionUpdate{Outbound: [][]byte{[]byte(`{"method":"initialized"}`), frame}}, err
}

func (p *appServerProtocol) startTurn(result json.RawMessage) (exectransport.InteractionUpdate, error) {
	if p.phase != 2 {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	var response struct {
		Sandbox struct {
			Type string `json:"type"`
		} `json:"sandbox"`
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(result, &response); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	return p.submitBrief(response.Thread.ID, settings.Reported{Sandbox: response.Sandbox.Type}, providerjson.Value{Reader: bytes.NewReader(result), End: int64(len(result))})
}

// submitBrief accepts the thread Codex set up and starts its first turn. The
// directory and settings are confirmed only live: replay has no request to
// compare them with.
func (p *appServerProtocol) submitBrief(threadID string, reported settings.Reported, result providerjson.Value) (exectransport.InteractionUpdate, error) {
	if !cxidentity.MatchesExpectation(p.expected, threadID) {
		return exectransport.InteractionUpdate{}, taskfault.ErrIdentityMismatch
	}
	if !p.replay {
		if !p.startedIn(reportedDirectory(result)) {
			return exectransport.InteractionUpdate{}, cxoutcome.ErrStartupDirectory
		}
		if err := p.confirmSettings(reported); err != nil {
			return exectransport.InteractionUpdate{}, err
		}
	}
	p.threadID = threadID
	p.phase = 3
	if p.record != nil {
		if err := p.record(tasksession.SessionIdentity{Provider: cxcontract.Provider, ConversationID: p.threadID}); err != nil {
			return exectransport.InteractionUpdate{}, err
		}
	}
	params := map[string]any{"threadId": p.threadID, "input": appServerText(p.brief)}
	if effort := cxargs.NativeEffort(p.request.RequestedConfig.Effort); effort != "" && !p.revision.matchesExec() {
		params["effort"] = effort
	}
	frame, err := appServerFrame("delegate-turn", "turn/start", params)
	p.brief = ""
	return exectransport.InteractionUpdate{Outbound: [][]byte{frame}}, err
}

func (p *appServerProtocol) confirmSettings(reported settings.Reported) error {
	if p.revision.matchesExec() {
		return settings.Confirm(p.request, reported)
	}
	return settings.ConfirmFullAccess(p.request, reported)
}

// reportedDirectory returns the directory in a thread response. A missing or
// unreadable report returns the empty string, which names no directory.
func reportedDirectory(result providerjson.Value) string {
	fields, err := result.Object("cwd")
	if err != nil {
		return ""
	}
	directory, err := streamfield.RequiredString(fields, "cwd", controlrecord.MaxControlRecordSize)
	if err != nil {
		return ""
	}
	return directory
}

func appServerText(text string) []any {
	return []any{map[string]any{"type": "text", "text": text, "textElements": []any{}}}
}

func (p *appServerProtocol) turnResponse(result json.RawMessage) (exectransport.InteractionUpdate, error) {
	var response struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err := json.Unmarshal(result, &response); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	return p.activateTurn(response.Turn.ID)
}

func (p *appServerProtocol) activateTurn(id string) (exectransport.InteractionUpdate, error) {
	if p.phase != 3 || id == "" || (p.turnID != "" && p.turnID != id) {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	if p.turnID == id {
		return exectransport.InteractionUpdate{}, nil
	}
	p.turnID = id
	caps := taskinteraction.InteractionCapabilities{SupportedModes: []string{p.request.Mode}, Clarification: true, Steering: true}
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "ready", TurnID: id, Capabilities: &caps}}}, nil
}

func (p *appServerProtocol) notification(envelope appServerEnvelope) (exectransport.InteractionUpdate, error) {
	switch envelope.Method {
	case "turn/started":
		var params struct {
			ThreadID string `json:"threadId"`
			Turn     struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		if err := json.Unmarshal(envelope.Params, &params); err != nil {
			return exectransport.InteractionUpdate{}, err
		}
		if params.ThreadID != p.threadID {
			return exectransport.InteractionUpdate{}, nil
		}
		if p.completed {
			return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionClosed
		}
		return p.activateTurn(params.Turn.ID)
	case "turn/completed":
		return p.completeTurn(envelope.Params)
	case "item/completed":
		return exectransport.InteractionUpdate{}, p.completeItem(envelope.Params)
	case "item/tool/requestUserInput":
		return p.requestInput(envelope)
	case "serverRequest/resolved":
		return p.resolveRequest(envelope.Params)
	case "error":
		return exectransport.InteractionUpdate{}, p.observeError(envelope.Params)
	default:
		if len(envelope.ID) > 0 {
			return denyAppServerRequest(envelope.ID)
		}
		return exectransport.InteractionUpdate{}, nil
	}
}

func denyAppServerRequest(id json.RawMessage) (exectransport.InteractionUpdate, error) {
	frame, err := json.Marshal(map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "Delegate clarification replies do not grant tool permissions"}})
	return exectransport.InteractionUpdate{Outbound: [][]byte{frame}}, err
}

func (p *appServerProtocol) completeTurn(data json.RawMessage) (exectransport.InteractionUpdate, error) {
	var params struct {
		ThreadID string `json:"threadId"`
		Turn     struct {
			ID     string          `json:"id"`
			Status string          `json:"status"`
			Error  json.RawMessage `json:"error"`
		} `json:"turn"`
	}
	if err := json.Unmarshal(data, &params); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if params.ThreadID != p.threadID {
		return exectransport.InteractionUpdate{}, nil
	}
	if p.turnID == "" || params.Turn.ID != p.turnID || p.completed {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	p.completed = true
	p.failed = p.failed || params.Turn.Status != "completed" || (len(params.Turn.Error) > 0 && string(params.Turn.Error) != "null")
	return exectransport.InteractionUpdate{Done: true}, nil
}

func (p *appServerProtocol) completeItem(data json.RawMessage) error {
	var params struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
		Item     struct {
			Type  string `json:"type"`
			Text  string `json:"text"`
			Phase string `json:"phase"`
		} `json:"item"`
	}
	if err := json.Unmarshal(data, &params); err != nil {
		return err
	}
	if params.ThreadID != p.threadID {
		return nil
	}
	if params.TurnID != p.turnID || p.completed {
		return taskinteraction.ErrInteractionConflict
	}
	if params.Item.Type == "agentMessage" && params.Item.Phase != "commentary" {
		p.final = params.Item.Text
	}
	return nil
}

type appServerQuestion struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	IsOther  bool   `json:"isOther"`
	Options  []struct {
		Label string `json:"label"`
	} `json:"options"`
}

func (p *appServerProtocol) requestInput(envelope appServerEnvelope) (exectransport.InteractionUpdate, error) {
	var params struct {
		ThreadID  string              `json:"threadId"`
		TurnID    string              `json:"turnId"`
		Blocking  bool                `json:"isBlocking"`
		Questions []appServerQuestion `json:"questions"`
	}
	if err := json.Unmarshal(envelope.Params, &params); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if params.ThreadID != p.threadID {
		return denyAppServerRequest(envelope.ID)
	}
	if p.completed || params.TurnID != p.turnID || len(envelope.ID) == 0 || len(p.requests) >= cxcontract.MaxTrackedItems {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	id := taskdigest.ComputeSHA256(envelope.ID)[:32]
	if _, exists := p.requests[id]; exists {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionConflict
	}
	p.requests[id] = envelope.ID
	request := taskinteraction.InteractionRequest{ID: id, TurnID: p.turnID, Blocking: params.Blocking}
	for _, question := range params.Questions {
		q := taskinteraction.InteractionQuestion{ID: question.ID, Text: question.Question, FreeText: question.IsOther || len(question.Options) == 0}
		for _, option := range question.Options {
			q.Options = append(q.Options, option.Label)
		}
		request.Questions = append(request.Questions, q)
	}
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "request", Request: &request}}}, nil
}

func (p *appServerProtocol) resolveRequest(data json.RawMessage) (exectransport.InteractionUpdate, error) {
	var params struct {
		ThreadID  string          `json:"threadId"`
		RequestID json.RawMessage `json:"requestId"`
	}
	if err := json.Unmarshal(data, &params); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if params.ThreadID != p.threadID {
		return exectransport.InteractionUpdate{}, nil
	}
	id := taskdigest.ComputeSHA256(params.RequestID)[:32]
	if _, exists := p.requests[id]; !exists {
		return exectransport.InteractionUpdate{}, nil
	}
	delete(p.requests, id)
	// Resolution can also mean native cancellation; it is not proof that an
	// answer was consumed. The separate sent receipt intentionally stays sent.
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "resolved", RequestID: id}}}, nil
}

func (p *appServerProtocol) Encode(message taskinteraction.InteractionMessage) ([]byte, error) {
	if p.completed || message.TurnID != p.turnID {
		return nil, taskinteraction.ErrInteractionClosed
	}
	switch message.Kind {
	case "steer":
		if p.revision.matchesExec() {
			return p.encodeGuidance(message)
		}
		if len(p.steering) >= cxcontract.MaxTrackedItems {
			return nil, taskinteraction.ErrInteractionUnavailable
		}
		p.steering[message.ID] = true
		return appServerFrame(steerRequestPrefix+message.ID, "turn/steer", map[string]any{"threadId": p.threadID, "expectedTurnId": p.turnID, "input": appServerText(message.Text)})
	case "reply":
		nativeID, exists := p.requests[message.RequestID]
		if !exists {
			return nil, taskinteraction.ErrInteractionRequest
		}
		answers := map[string]any{}
		for id, values := range message.Answers {
			answers[id] = map[string]any{"answers": values}
		}
		return json.Marshal(map[string]any{"id": nativeID, "result": map[string]any{"answers": answers}})
	default:
		return nil, taskinteraction.ErrInteractionRequest
	}
}

func (p *appServerProtocol) steerResponse(id string, envelope appServerEnvelope) (exectransport.InteractionUpdate, error) {
	messageID := strings.TrimPrefix(id, steerRequestPrefix)
	if p.replay {
		return exectransport.InteractionUpdate{}, recordid.ValidateTaskID(messageID)
	}
	if !p.steering[messageID] {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	delete(p.steering, messageID)
	delivery := taskinteraction.InteractionDelivery{MessageID: messageID, State: "acknowledged"}
	if len(envelope.Error) > 0 && string(envelope.Error) != "null" {
		delivery.State = "rejected"
		delivery.Reason = steeringRejected
	} else {
		var result struct {
			TurnID string `json:"turnId"`
		}
		if err := json.Unmarshal(envelope.Result, &result); err != nil {
			return exectransport.InteractionUpdate{}, err
		}
		if result.TurnID != p.turnID {
			return exectransport.InteractionUpdate{}, taskfault.ErrIdentityMismatch
		}
	}
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "delivery", Delivery: &delivery}}}, nil
}

func (p *appServerProtocol) Complete() error {
	if !p.completed || p.failed {
		return cxoutcome.ErrInteractiveTurnIncomplete
	}
	return nil
}

func (p *appServerProtocol) observeError(data json.RawMessage) error {
	var params struct {
		ThreadID  string `json:"threadId"`
		TurnID    string `json:"turnId"`
		WillRetry *bool  `json:"willRetry"`
		Error     *struct {
			Message *string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &params); err != nil {
		return err
	}
	if params.ThreadID == "" || params.TurnID == "" || params.WillRetry == nil || params.Error == nil || params.Error.Message == nil {
		return task.ErrEvidenceFault
	}
	if params.ThreadID != p.threadID {
		return nil
	}
	if params.TurnID != p.turnID {
		return taskfault.ErrIdentityMismatch
	}
	p.failed = p.failed || !*params.WillRetry
	return nil
}
