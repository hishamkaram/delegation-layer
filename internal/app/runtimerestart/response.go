package runtimerestart

import (
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
)

// Custody is a dated resident observation; Phase is the restart journal's
// observation. Neither field establishes provider authentication or task outcome.
type Response struct {
	OperationPending bool                               `json:"operation_pending,omitempty"`
	FromStartup      string                             `json:"from_startup"`
	Phase            infrarestart.RuntimeRestartPhase   `json:"phase,omitempty"`
	SuccessorStartup string                             `json:"successor_startup,omitempty"`
	Custody          infrarestart.RuntimeRestartCustody `json:"custody,omitempty"`
	ObservedAt       string                             `json:"observed_at,omitempty"`
}
