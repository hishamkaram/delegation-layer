package acp

import (
	"encoding/json"
	"errors"
	"fmt"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/accounting"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation/typed"
	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp/prompt"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

const (
	stopEndTurn  = "end_turn"
	messageChunk = "agent_message_chunk"

	reasonRefused = "Antigravity refused the guidance. It takes none while a question waits for an answer"
)

// typedAnswers is how Antigravity names the field that takes a typed answer.
var typedAnswers = typed.Naming{KeySuffix: "_other", Title: func(string) string { return "Other" }}

// promptAnswer settles one prompt. Guidance makes Antigravity answer the prompt
// before it at once and go on under the new one, so only the answer that leaves
// no prompt waiting ends the turn.
func (p *protocol) promptAnswer(id string, message acpwire.Message) (exectransport.InteractionUpdate, error) {
	if p.phase != prompting {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: answer to a prompt before the brief was sent", acpwire.ErrProtocol)
	}
	if err := p.prompts.Answered(id); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if message.Failed {
		return p.promptRefused(id, message.Err)
	}
	if err := p.endTurn(message.Result); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	p.refusedLast, p.answeredAt = false, p.at
	return p.settle(id, "acknowledged", ""), nil
}

func (p *protocol) endTurn(result providerjson.Value) error {
	fields, err := result.Object("stopReason", "usage")
	if err != nil {
		return fmt.Errorf("%w: prompt result: %w", acpwire.ErrProtocol, err)
	}
	reason, err := acpwire.StopReason(fields)
	if err != nil {
		return err
	}
	if reason != stopEndTurn {
		return errStopped(reason)
	}
	if p.text.Answered() {
		return errNotice
	}
	p.usage = accounting.Usage{}
	if usage, ok := fields["usage"]; ok {
		p.usage = accounting.Parse(usage)
	}
	return nil
}

// promptRefused rejects guidance that Antigravity answered with an error while
// the turn goes on. An error on the last waiting prompt belongs to the turn. A
// replay cannot see which prompts wait, so it judges that at the end.
func (p *protocol) promptRefused(id string, failure providerjson.Value) (exectransport.InteractionUpdate, error) {
	if _, err := acpwire.ErrorCode(failure); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	p.refusedLast = true
	if id == prompt.Brief || (!p.replay && !p.prompts.Waiting()) {
		return exectransport.InteractionUpdate{}, errPromptRefused
	}
	return p.settle(id, "rejected", reasonRefused), nil
}

func (p *protocol) settle(id, state, reason string) exectransport.InteractionUpdate {
	var update exectransport.InteractionUpdate
	if messageID, guidance := prompt.MessageID(id); guidance {
		update.Events = []taskinteraction.InteractionEvent{{Kind: "delivery", Delivery: &taskinteraction.InteractionDelivery{MessageID: messageID, State: state, Reason: reason}}}
	}
	if !p.replay && !p.prompts.Waiting() {
		p.phase = finished
		update.Done = true
	}
	return update
}

// Encode translates one user message into the frame that carries it.
func (p *protocol) Encode(message taskinteraction.InteractionMessage) ([]byte, error) {
	if p.phase != prompting || message.TurnID != p.taskID {
		return nil, taskinteraction.ErrInteractionClosed
	}
	switch message.Kind {
	case "steer":
		id := prompt.Steer(message.ID)
		frame, err := prompt.Encode(id, p.session, message.Text)
		if err != nil {
			return nil, err
		}
		return frame, p.prompts.Sent(id)
	case "reply":
		return p.questions.Answer(message.RequestID, message.ID, func(native json.RawMessage, form typed.Form) ([]byte, error) {
			reply, err := form.Reply(message.Action, message.Answers)
			if err != nil {
				return nil, err
			}
			return acpwire.EncodeQuestionReply(native, reply)
		})
	default:
		return nil, taskinteraction.ErrInteractionRequest
	}
}

// notification reads the text of the answer. Every other update only shows
// progress.
func (p *protocol) notification(message acpwire.Message) error {
	if message.Method != acpwire.MethodSessionUpdate || p.phase != prompting {
		return nil
	}
	fields, err := p.ownParams(message.Params, "update")
	if err != nil {
		return err
	}
	update, err := acpwire.RequiredObject(fields, "update", "sessionUpdate", "messageId", "content")
	if err != nil {
		return err
	}
	kind, err := acpwire.RequiredString(update, "sessionUpdate", acpwire.MaxControlBytes)
	if err != nil || kind != messageChunk {
		return err
	}
	content, err := acpwire.RequiredObject(update, "content", "type", "text")
	if err != nil {
		return err
	}
	if kind, err = acpwire.RequiredString(content, "type", acpwire.MaxControlBytes); err != nil || kind != "text" {
		return err
	}
	text, ok := content["text"]
	if !ok {
		return fmt.Errorf("%w: text content has no text", acpwire.ErrProtocol)
	}
	// The text that a slash command prints can have no message ID.
	messageID := ""
	if _, named := update["messageId"]; named {
		if messageID, err = acpwire.RequiredString(update, "messageId", acpwire.MaxControlBytes); err != nil {
			return err
		}
	}
	return p.text.Chunk(messageID, text)
}

// ownParams reads the params of a message that must name this conversation.
func (p *protocol) ownParams(params providerjson.Value, names ...string) (map[string]providerjson.Value, error) {
	fields, err := params.Object(append(names, "sessionId")...)
	if err != nil {
		return nil, fmt.Errorf("%w: params: %w", acpwire.ErrProtocol, err)
	}
	session, err := acpwire.RequiredString(fields, "sessionId", acpwire.MaxControlBytes)
	if err != nil {
		return nil, err
	}
	if session != p.session {
		return nil, fmt.Errorf("%w: Antigravity named another conversation", taskfault.ErrIdentityMismatch)
	}
	return fields, nil
}

func (p *protocol) nativeRequest(message acpwire.Message) (exectransport.InteractionUpdate, error) {
	id, err := acpwire.RequestID(message.ID)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	switch message.Method {
	case acpwire.MethodPermission:
		return p.permission(id, message.Params)
	case elicitation.Method:
		return p.question(id, message.Params)
	default:
		return reply(acpwire.EncodeError(id, acpwire.CodeMethodNotFound, "Method not found"))
	}
}

func reply(frame []byte, err error) (exectransport.InteractionUpdate, error) {
	return exectransport.InteractionUpdate{Outbound: [][]byte{frame}}, err
}

// permission turns down every request that Antigravity still sends. The launch
// already grants what an ordinary task may do without asking, and an ordinary
// task cannot ask, so approving more here would widen the same permission.
func (p *protocol) permission(id json.RawMessage, params providerjson.Value) (exectransport.InteractionUpdate, error) {
	fields, err := p.ownParams(params, "options")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	options, ok := fields["options"]
	if !ok {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: permission request has no options", acpwire.ErrProtocol)
	}
	option, err := acpwire.PermissionOption(options, acpwire.RejectOnce)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if option == "" {
		return reply(acpwire.EncodePermissionReply(id, acpwire.PermissionOutcome{Outcome: "cancelled"}))
	}
	return reply(acpwire.EncodePermissionReply(id, acpwire.PermissionOutcome{Outcome: "selected", OptionID: option}))
}

// question shows one form question. One that cannot be shown is declined, never
// guessed, and the agent goes on without the answer.
func (p *protocol) question(id json.RawMessage, params providerjson.Value) (exectransport.InteractionUpdate, error) {
	form, err := p.questionForm(params)
	switch {
	case errors.Is(err, elicitation.ErrMode):
		p.declined.Add(p.at)
		return reply(acpwire.EncodeError(id, elicitation.InvalidParams, "only form questions are supported"))
	case errors.Is(err, elicitation.ErrUnsupported):
		p.declined.Add(p.at)
		return reply(acpwire.EncodeQuestionReply(id, elicitation.Declined()))
	case err != nil:
		return exectransport.InteractionUpdate{}, err
	}
	// Saved output does not show which questions were answered.
	if p.replay {
		return exectransport.InteractionUpdate{}, nil
	}
	requestID, events, err := p.questions.Open(id, form)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	return exectransport.InteractionUpdate{Events: append(events, taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{
		ID: requestID, TurnID: p.taskID, Questions: form.Questions(), Blocking: true, Dismissible: true,
	}})}, nil
}

func (p *protocol) questionForm(params providerjson.Value) (typed.Form, error) {
	if err := elicitation.CheckMode(params); errors.Is(err, elicitation.ErrMode) {
		return typed.Form{}, err
	}
	if p.phase != prompting {
		return typed.Form{}, elicitation.ErrUnsupported
	}
	if _, err := p.ownParams(params); err != nil {
		return typed.Form{}, err
	}
	form, err := elicitation.Parse(params)
	if err != nil {
		return typed.Form{}, err
	}
	return typed.Fold(form, typedAnswers), nil
}
