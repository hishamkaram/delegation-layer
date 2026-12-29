package userfixture

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Protocol is a line protocol: "ask ID" opens a question, "resolved ID"
// confirms it and "done" ends the turn.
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
	case "resolved":
		return transport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "resolved", RequestID: id}}}, nil
	case "ready":
		return transport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "ready", TurnID: "turn-1", Capabilities: &taskinteraction.InteractionCapabilities{Clarification: true, Steering: true}}}}, nil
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
		return []byte("answer " + message.RequestID), nil
	}
	return []byte(message.Text), nil
}

func (p *Protocol) Complete() error {
	if !p.Done {
		return task.ErrEvidenceFault
	}
	return nil
}
