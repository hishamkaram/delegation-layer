package userfixture

import (
	"github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

type Protocol struct{ Done bool }

func (p *Protocol) Start([]byte) ([][]byte, error) { return nil, nil }
func (p *Protocol) Receive(line []byte) (transport.InteractionUpdate, error) {
	switch string(line) {
	case "ready":
		return transport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "ready", TurnID: "turn-1", Capabilities: &taskinteraction.InteractionCapabilities{Steering: true}}}}, nil
	case "done":
		p.Done = true
		return transport.InteractionUpdate{Done: true}, nil
	default:
		return transport.InteractionUpdate{}, task.ErrEvidenceFault
	}
}

func (p *Protocol) Encode(message taskinteraction.InteractionMessage) ([]byte, error) {
	return []byte(message.Text), nil
}

func (p *Protocol) Complete() error {
	if !p.Done {
		return task.ErrEvidenceFault
	}
	return nil
}
