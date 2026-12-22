package supervisorupgrade

import (
	"github.com/hishamkaram/delegation-layer/internal/app/predecessor"

	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradediagnostic"
)

// Response is bounded control metadata. The canonical journal
// retains full predecessor/target bindings; public output never exposes them.
type Response struct {
	PredecessorObservation *predecessor.Observation `json:"predecessor_observation,omitempty"`
	OperationID            string                   `json:"operation_id"`
	Mode                   string                   `json:"mode"`
	Phase                  string                   `json:"phase"`
	Completed              bool                     `json:"completed,omitempty"`
	Abandoned              bool                     `json:"abandoned,omitempty"`
	CompletionCommand      []string                 `json:"completion_command,omitempty"`
	Diagnostic             *Diagnostic              `json:"diagnostic,omitempty"`
}

// Diagnostic is a dated journal observation, separate from
// readiness and from any preceding maintenance failure.
type Diagnostic struct {
	upgradediagnostic.Diagnostic
	ObservedAt string `json:"observed_at"`
}
