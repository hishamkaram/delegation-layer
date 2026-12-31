package acp

import (
	"encoding/json"
	"fmt"
	"strconv"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/accounting"
	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// response handles the reply to the single outstanding request. A response
// to anything else, including a second response to an answered request, is a
// protocol fault. A native JSON-RPC error ends the turn and closes input.
func (s *acpSession) response(message acpwire.Message) (exectransport.InteractionUpdate, error) {
	if s.user != nil {
		if messageID, steering, err := acpwire.SteeringMessageID(message.ID); err != nil || steering {
			return s.steered(messageID, message, err)
		}
	}
	id, err := acpwire.ResponseID(message.ID)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if s.pending == 0 || id != s.pending {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: response %d does not match the outstanding request", acpwire.ErrProtocol, id)
	}
	if message.Failed {
		code, codeErr := acpwire.ErrorCode(message.Err)
		if codeErr != nil {
			return exectransport.InteractionUpdate{}, codeErr
		}
		return s.finish(acpTerminalNativeError, fmt.Sprintf("%s request %d returned JSON-RPC error %d", s.method, id, code)), nil
	}
	switch s.phase {
	case acpPhaseInitializing:
		return s.initialized(message.Result)
	case acpPhaseOpening:
		return s.opened(message.Result)
	case acpPhaseConfiguring:
		return s.configured(message.Result)
	case acpPhasePrompting:
		return s.prompted(message.Result)
	case acpPhaseNew, acpPhaseTerminal:
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: no outstanding request", acpwire.ErrProtocol)
	default:
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: unknown phase", acpwire.ErrProtocol)
	}
}

// initialized validates protocol negotiation and, for a continuation, the
// native session/resume capability, then opens or resumes the session.
// session/resume attaches the exact recorded session without replaying its
// history as updates.
func (s *acpSession) initialized(result providerjson.Value) (exectransport.InteractionUpdate, error) {
	fields, err := result.Object("protocolVersion", "agentCapabilities", "_meta")
	if err != nil {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: initialize result: %w", acpwire.ErrProtocol, err)
	}
	version, ok := fields["protocolVersion"]
	if !ok {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: initialize result has no protocolVersion", acpwire.ErrProtocol)
	}
	if raw, rawErr := version.Raw(16); rawErr != nil || string(raw) != strconv.Itoa(acpwire.ProtocolVersion) {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: native agent did not negotiate ACP protocol version %d", acpwire.ErrProtocol, acpwire.ProtocolVersion)
	}
	if s.user != nil {
		s.user.steerable = acpwire.SteeringSupported(fields)
	}
	if s.expected == "" {
		return acpSend(s, acpPhaseOpening, acpwire.MethodSessionNew, acpwire.NewSessionParams{Cwd: s.outboundCwd()})
	}
	capabilities, err := acpwire.RequiredObject(fields, "agentCapabilities", "sessionCapabilities")
	if err == nil {
		capabilities, err = acpwire.RequiredObject(capabilities, "sessionCapabilities", "resume")
	}
	if err == nil {
		_, err = acpwire.RequiredObject(capabilities, "resume")
	}
	if err != nil {
		return exectransport.InteractionUpdate{}, fmt.Errorf("native agent does not advertise session/resume: %w", err)
	}
	return acpSend(s, acpPhaseOpening, acpwire.MethodSessionResume, acpwire.ResumeSessionParams{SessionID: s.expected, Cwd: s.outboundCwd()})
}

func (s *acpSession) outboundCwd() string {
	if s.outbound == nil {
		return ""
	}
	return s.outbound.cwd
}

// opened binds the exact native session and records it once through the
// core-owned callback. A resume response may omit the identifier; one that
// names it must name the expected session.
func (s *acpSession) opened(result providerjson.Value) (exectransport.InteractionUpdate, error) {
	fields, err := result.Object("sessionId")
	if err != nil {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: session result: %w", acpwire.ErrProtocol, err)
	}
	id := s.expected
	if _, present := fields["sessionId"]; present || id == "" {
		if id, err = acpwire.SessionID(fields, "sessionId"); err != nil {
			return exectransport.InteractionUpdate{}, err
		}
	}
	if s.expected != "" && id != s.expected {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: resumed OpenCode session differs from the recorded session", taskfault.ErrIdentityMismatch)
	}
	s.session = id
	if s.outbound != nil {
		if err = s.outbound.record(tasksession.SessionIdentity{Provider: opconfig.ProviderOpenCodeRun, ConversationID: id}); err != nil {
			return exectransport.InteractionUpdate{}, fmt.Errorf("recording OpenCode session identity: %w", err)
		}
	}
	return s.advance()
}

// advance sends the next configuration option, or the prompt once every
// option is acknowledged.
func (s *acpSession) advance() (exectransport.InteractionUpdate, error) {
	if s.applied < len(s.settings) {
		setting := s.settings[s.applied]
		return acpSend(s, acpPhaseConfiguring, acpwire.MethodSetConfigOption, acpwire.SetConfigOptionParams{SessionID: s.session, ConfigID: setting.id, Value: setting.value})
	}
	var prompt json.RawMessage
	if s.outbound != nil {
		prompt = s.outbound.prompt
	}
	update, err := acpSend(s, acpPhasePrompting, acpwire.MethodSessionPrompt, acpwire.PromptParams{SessionID: s.session, Prompt: prompt})
	if err == nil && s.user != nil && s.outbound != nil {
		update.Events = append(update.Events, s.user.ready(s.mode))
	}
	return update, err
}

// configured requires the native acknowledgement of the option just set and
// of every option set before it, so a later change cannot silently revert an
// earlier one. A missing or different value refuses before the prompt.
func (s *acpSession) configured(result providerjson.Value) (exectransport.InteractionUpdate, error) {
	fields, err := result.Object("configOptions")
	if err != nil {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: set_config_option result: %w", acpwire.ErrProtocol, err)
	}
	options, ok := fields["configOptions"]
	if !ok {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: set_config_option result has no configOptions", acpwire.ErrProtocol)
	}
	applied := s.settings[:s.applied+1]
	acknowledged := make([]bool, len(applied))
	seen := make([]bool, len(applied))
	err = options.Array(func(option providerjson.Value) error {
		return acknowledgeACPOption(option, applied, acknowledged, seen)
	})
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	for index, ok := range acknowledged {
		if !ok {
			return s.finish(acpTerminalUnacknowledged, fmt.Sprintf("native config option %q did not acknowledge the requested value", applied[index].id)), nil
		}
	}
	s.applied++
	return s.advance()
}

func acknowledgeACPOption(option providerjson.Value, applied []acpSetting, acknowledged, seen []bool) error {
	fields, err := option.Object("id", "currentValue")
	if err != nil {
		return fmt.Errorf("%w: config option: %w", acpwire.ErrProtocol, err)
	}
	id, err := acpwire.RequiredString(fields, "id", acpwire.MaxControlBytes)
	if err != nil {
		return err
	}
	for index, setting := range applied {
		if setting.id != id {
			continue
		}
		if seen[index] {
			return fmt.Errorf("%w: config option %q is reported twice", acpwire.ErrProtocol, id)
		}
		seen[index] = true
		current, currentErr := acpwire.RequiredString(fields, "currentValue", acpwire.MaxControlBytes)
		if currentErr != nil {
			return currentErr
		}
		acknowledged[index] = current == setting.value
	}
	return nil
}

// prompted applies the completion rule: only stopReason end_turn completes.
// Usage is optional advisory accounting and never decides completion.
func (s *acpSession) prompted(result providerjson.Value) (exectransport.InteractionUpdate, error) {
	fields, err := result.Object("stopReason", "usage")
	if err != nil {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: prompt result: %w", acpwire.ErrProtocol, err)
	}
	reason, err := acpwire.StopReason(fields)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if usage, present := fields["usage"]; present {
		s.usage = accounting.Parse(usage)
	}
	if reason != "end_turn" {
		s.stopReason = reason
		return s.finish(acpTerminalStopped, "stopReason "+reason), nil
	}
	return s.finish(acpTerminalEndTurn, ""), nil
}

// notification validates every session/update against the task session.
// Root and child updates both carry the root session ID; child updates are
// tagged and excluded from the answer. Only root agent_message_chunk text
// during the prompt forms the answer. Other notification methods and update
// kinds carry no completion authority and remain in raw stdout; a tool call
// update, root or child, is only observed for an unshown question and for the
// steps of a guided turn. An interactive task also accepts the withdrawal of a
// question.
func (s *acpSession) notification(message acpwire.Message) (exectransport.InteractionUpdate, error) {
	switch {
	case message.Method == acpwire.MethodSessionUpdate:
		return exectransport.InteractionUpdate{}, s.sessionUpdate(message)
	case message.Method == acpwire.MethodCancelRequest && s.user != nil:
		return s.withdrawn(message.Params)
	default:
		return exectransport.InteractionUpdate{}, nil
	}
}

func (s *acpSession) sessionUpdate(message acpwire.Message) error {
	fields, err := message.Params.Object("sessionId", "update")
	if err != nil {
		return fmt.Errorf("%w: session/update params: %w", acpwire.ErrProtocol, err)
	}
	id, err := acpwire.SessionID(fields, "sessionId")
	if err != nil {
		return err
	}
	if err = acpwire.RequireTaskSession(s.session, id); err != nil {
		return err
	}
	update, err := acpwire.RequiredObject(fields, "update", "sessionUpdate", "content", "_meta")
	if err != nil {
		return err
	}
	kind, err := acpwire.RequiredString(update, "sessionUpdate", acpwire.MaxControlBytes)
	if err != nil {
		return err
	}
	if kind == "tool_call_update" && s.phase == acpPhasePrompting {
		s.questions.Observe(fields["update"], s.record)
	}
	if s.phase == acpPhasePrompting {
		s.answer.steps().Update(kind, fields["update"])
	}
	if kind != "agent_message_chunk" {
		return nil
	}
	child, err := acpwire.ChildTagged(update)
	if err != nil || child {
		return err
	}
	return s.rootText(update, fields["update"])
}

// rootText streams one root answer chunk. Root answer text outside the active
// prompt cannot belong to this task's single turn. Every root chunk inside
// the prompt, text or not, is a message boundary observation; raw is the
// whole update, so the selector reads its messageId without the reducer.
func (s *acpSession) rootText(update map[string]providerjson.Value, raw providerjson.Value) error {
	if s.phase != acpPhasePrompting {
		return fmt.Errorf("%w: root answer text outside the task prompt", acpwire.ErrProtocol)
	}
	s.answer.message(raw, s.record)
	content, err := acpwire.RequiredObject(update, "content", "type", "text")
	if err != nil {
		return err
	}
	kind, err := acpwire.RequiredString(content, "type", acpwire.MaxControlBytes)
	if err != nil || kind != "text" {
		return err
	}
	text, ok := content["text"]
	if !ok {
		return fmt.Errorf("%w: text content has no text", acpwire.ErrProtocol)
	}
	return s.answer.add(text)
}

// agentRequest answers a native request while the turn is open. Only
// permission requests are supported, and questions in an interactive task.
// Filesystem and terminal capabilities were not advertised, so any other method
// receives "method not found". After the terminal response no reply can be sent.
func (s *acpSession) agentRequest(message acpwire.Message) (exectransport.InteractionUpdate, error) {
	id, err := acpwire.RequestID(message.ID)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if s.phase == acpPhaseTerminal {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: native request after the terminal response", acpwire.ErrProtocol)
	}
	if message.Method == acpwire.MethodPermission {
		return s.permission(id, message.Params)
	}
	if message.Method == elicitation.Method && s.user != nil {
		return s.question(id, message.Params)
	}
	return s.reply(func() ([]byte, error) { return acpwire.EncodeMethodNotFound(id) })
}

// permission applies the deterministic mode policy: workspace-write selects
// the offered allow_once option, read-only selects reject_once. Read-only
// without a reject option cancels the request; workspace-write without
// allow_once is a protocol fault.
func (s *acpSession) permission(id json.RawMessage, params providerjson.Value) (exectransport.InteractionUpdate, error) {
	if s.phase != acpPhasePrompting {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: permission request outside the task prompt", acpwire.ErrProtocol)
	}
	fields, err := params.Object("sessionId", "toolCall", "options")
	if err != nil {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: permission params: %w", acpwire.ErrProtocol, err)
	}
	session, err := acpwire.SessionID(fields, "sessionId")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if err = acpwire.RequireTaskSession(s.session, session); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if _, err = acpwire.RequiredObject(fields, "toolCall"); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	toolKind := acpwire.ToolKind(fields["toolCall"])
	options, ok := fields["options"]
	if !ok {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: permission request has no options", acpwire.ErrProtocol)
	}
	kind := acpwire.RejectOnce
	if s.mode == opconfig.ModeWorkspaceWrite {
		kind = acpwire.AllowOnce
	}
	optionID, err := acpwire.PermissionOption(options, kind)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	outcome := acpwire.PermissionOutcome{Outcome: "selected", OptionID: optionID}
	if optionID == "" {
		if kind == acpwire.AllowOnce {
			return exectransport.InteractionUpdate{}, fmt.Errorf("%w: workspace-write permission request offers no allow_once option", acpwire.ErrProtocol)
		}
		outcome = acpwire.PermissionOutcome{Outcome: "cancelled"}
	}
	if kind == acpwire.RejectOnce {
		s.refused.add(toolKind, s.record)
	}
	return s.reply(func() ([]byte, error) { return acpwire.EncodePermissionReply(id, outcome) })
}
