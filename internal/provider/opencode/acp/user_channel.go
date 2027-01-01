package acp

import (
	"encoding/json"
	"errors"
	"fmt"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation/pending"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation/typed"
	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/question/asked"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/steering"
	ocwire "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// typedAnswers is how OpenCode names the field that takes a typed answer.
var typedAnswers = typed.Naming{KeySuffix: "_custom", Title: func(main string) string { return main + " (other)" }}

// acpUserChannel is the part of the reducer that only an interactive task has:
// the questions OpenCode waits on and the guidance sent to it. A replay sees
// the questions and the responses to guidance, but never what was sent.
type acpUserChannel struct {
	// turnID names the one turn of the task.
	turnID    string
	steerable bool
	guidance  steering.Messages
	requests  pending.Requests[typed.Form]
	asked     asked.Log
}

func (u *acpUserChannel) ready(mode string) taskinteraction.InteractionEvent {
	return taskinteraction.InteractionEvent{Kind: "ready", TurnID: u.turnID, Capabilities: &taskinteraction.InteractionCapabilities{
		SupportedModes: []string{mode}, Clarification: true, Steering: u.steerable,
	}}
}

// encode translates one user message into the native frame that carries it.
func (s *acpSession) encode(message taskinteraction.InteractionMessage) ([]byte, error) {
	if s.phase != acpPhasePrompting || message.TurnID != s.user.turnID {
		return nil, taskinteraction.ErrInteractionClosed
	}
	switch message.Kind {
	case "steer":
		return s.steer(message)
	case "reply":
		return s.user.requests.Answer(message.RequestID, message.ID, func(native json.RawMessage, form typed.Form) ([]byte, error) {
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

func (s *acpSession) steer(message taskinteraction.InteractionMessage) ([]byte, error) {
	if !s.user.steerable {
		return nil, taskinteraction.ErrInteractionUnavailable
	}
	frame, err := ocwire.EncodeSteering(message.ID, s.session, message.Text)
	if err != nil {
		return nil, err
	}
	if err = s.user.guidance.Send(message.ID); err != nil {
		return nil, err
	}
	return frame, nil
}

// steered handles the response to one guidance message. A refusal rejects the
// message and never the turn. A response after the turn ended changes nothing.
func (s *acpSession) steered(messageID string, response acpwire.Message, err error) (exectransport.InteractionUpdate, error) {
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	answer := s.user.guidance.Answer
	if s.outbound == nil {
		answer = s.user.guidance.Replay
	}
	if err = answer(messageID); err != nil {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: %w", acpwire.ErrProtocol, err)
	}
	switch s.phase {
	case acpPhasePrompting:
	case acpPhaseTerminal:
		return exectransport.InteractionUpdate{}, nil
	case acpPhaseNew, acpPhaseInitializing, acpPhaseOpening, acpPhaseConfiguring:
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: guidance was answered before the task prompt", acpwire.ErrProtocol)
	}
	if !ocwire.SteeringRefused(response) {
		s.answer.steps().Accepted()
		return exectransport.InteractionUpdate{}, nil
	}
	if s.outbound == nil {
		return exectransport.InteractionUpdate{}, nil
	}
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "delivery", Delivery: &taskinteraction.InteractionDelivery{
		MessageID: messageID, State: "rejected", Reason: "OpenCode did not take the guidance into the running turn",
	}}}}, nil
}

// question shows one form question. One that cannot be shown is declined, never
// guessed, and OpenCode decides how the turn goes on.
func (s *acpSession) question(id json.RawMessage, params providerjson.Value) (exectransport.InteractionUpdate, error) {
	form, err := s.questionForm(params)
	switch {
	case errors.Is(err, elicitation.ErrMode):
		s.user.asked.Refused(s.record)
		return s.reply(func() ([]byte, error) { return ocwire.EncodeQuestionMode(id) })
	case errors.Is(err, elicitation.ErrUnsupported):
		s.user.asked.Refused(s.record)
		return s.reply(func() ([]byte, error) { return acpwire.EncodeQuestionReply(id, elicitation.Declined()) })
	case err != nil:
		return exectransport.InteractionUpdate{}, err
	}
	s.user.asked.Shown(s.record)
	if s.outbound == nil {
		return exectransport.InteractionUpdate{}, nil
	}
	requestID, events, err := s.user.requests.Open(id, form)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	return exectransport.InteractionUpdate{Events: append(events, taskinteraction.InteractionEvent{Kind: "request", Request: &taskinteraction.InteractionRequest{
		ID: requestID, TurnID: s.user.turnID, Questions: form.Questions(), Blocking: true, Dismissible: true,
	}})}, nil
}

// questionForm reads a question of the running prompt. ACP lets a question
// belong to another request instead of a session, and those are not shown.
func (s *acpSession) questionForm(params providerjson.Value) (typed.Form, error) {
	if err := elicitation.CheckMode(params); errors.Is(err, elicitation.ErrMode) {
		return typed.Form{}, err
	}
	fields, err := params.Object("sessionId")
	if err != nil {
		return typed.Form{}, fmt.Errorf("%w: question params: %w", acpwire.ErrProtocol, err)
	}
	if _, named := fields["sessionId"]; !named || s.phase != acpPhasePrompting {
		return typed.Form{}, elicitation.ErrUnsupported
	}
	session, err := ocwire.SessionID(fields, "sessionId")
	if err != nil {
		return typed.Form{}, err
	}
	if err = ocwire.RequireTaskSession(s.session, session); err != nil {
		return typed.Form{}, err
	}
	form, err := elicitation.Parse(params)
	if err != nil {
		return typed.Form{}, err
	}
	return typed.Fold(form, typedAnswers), nil
}

// withdrawn ends a question OpenCode no longer waits for. It gets one response:
// the reply already reserved for it, or the cancellation.
func (s *acpSession) withdrawn(params providerjson.Value) (exectransport.InteractionUpdate, error) {
	native, err := ocwire.CancelledRequest(params)
	if err != nil || s.phase != acpPhasePrompting {
		return exectransport.InteractionUpdate{}, err
	}
	events, respond := s.user.requests.Withdraw(native)
	if !respond {
		return exectransport.InteractionUpdate{Events: events}, nil
	}
	update, err := s.reply(func() ([]byte, error) { return ocwire.EncodeQuestionCancelled(native) })
	update.Events = events
	return update, err
}
