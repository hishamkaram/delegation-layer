package userfixture

import (
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
)

// Protocol is a line protocol: "ask ID" opens a question, "offer ID" opens one
// whose options have values, "resolved ID" confirms either and "done" ends the
// turn. "size N" opens a question whose text has N bytes. "blocked" and "resumed" report whether the provider can go on.
type Protocol struct {
	Done bool
	// EncodeFault refuses every message the provider would be sent.
	EncodeFault error
}

func (p *Protocol) Start([]byte) ([][]byte, error) { return nil, nil }
func (p *Protocol) Receive(line []byte) (transport.InteractionUpdate, error) {
	command, id, _ := strings.Cut(string(line), " ")
	switch command {
	case "ask":
		request := taskinteraction.InteractionRequest{ID: id, TurnID: "turn-1", Questions: []taskinteraction.InteractionQuestion{{ID: "choice", Text: "Which?", FreeText: true}}}
		return transport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "request", Request: &request}}}, nil
	case "offer":
		request := taskinteraction.InteractionRequest{ID: id, TurnID: "turn-1", Questions: []taskinteraction.InteractionQuestion{{ID: "mode", Text: "Which mode?", Choices: []choice.Choice{{Label: "Fast mode", Value: "opt-7"}, {Label: "Safe mode", Value: "opt-9"}}}}}
		return transport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "request", Request: &request}}}, nil
	case "size":
		size, err := strconv.Atoi(id)
		if err != nil {
			return transport.InteractionUpdate{}, err
		}
		request := taskinteraction.InteractionRequest{ID: "size-" + id, TurnID: "turn-1", Questions: []taskinteraction.InteractionQuestion{{ID: "choice", Text: strings.Repeat("q", size), FreeText: true}}}
		return transport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "request", Request: &request}}}, nil
	case "resolved":
		return transport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "resolved", RequestID: id}}}, nil
	case "ready":
		return transport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "ready", TurnID: "turn-1", Capabilities: &taskinteraction.InteractionCapabilities{Clarification: true, Steering: true}}}}, nil
	case "blocked":
		return transport.InteractionUpdate{Progress: transport.ProgressBlocked}, nil
	case "resumed":
		return transport.InteractionUpdate{Progress: transport.ProgressResumed}, nil
	case "done":
		p.Done = true
		return transport.InteractionUpdate{Done: true}, nil
	default:
		return transport.InteractionUpdate{}, task.ErrEvidenceFault
	}
}

func (p *Protocol) Encode(message taskinteraction.InteractionMessage) ([]byte, error) {
	if p.EncodeFault != nil {
		return nil, p.EncodeFault
	}
	if message.Kind == "reply" {
		return []byte(strings.Join(append([]string{"answer", message.RequestID}, message.Answers["mode"]...), " ")), nil
	}
	return []byte(message.Text), nil
}

func (p *Protocol) Complete() error {
	if !p.Done {
		return task.ErrEvidenceFault
	}
	return nil
}

// Unconfirmed is a Protocol whose provider never confirms an answer: a written
// reply is all that ends its question.
type Unconfirmed struct {
	Protocol
	replies map[string]string
}

func (p *Unconfirmed) Encode(message taskinteraction.InteractionMessage) ([]byte, error) {
	data, err := p.Protocol.Encode(message)
	if err == nil && message.Kind == "reply" {
		p.replies = map[string]string{message.ID: message.RequestID}
	}
	return data, err
}

func (p *Unconfirmed) Written(messageID string) []taskinteraction.InteractionEvent {
	request, replied := p.replies[messageID]
	if !replied {
		return nil
	}
	delete(p.replies, messageID)
	return []taskinteraction.InteractionEvent{{Kind: "resolved", RequestID: request}}
}
