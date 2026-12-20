package settlementview

import (
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
)

// Response keeps human maintenance permission separate from native
// execution and publication. A challenge proves freshness, never human identity.
type Response struct {
	TargetKind               string   `json:"target_kind,omitempty"`
	OperationID              string   `json:"operation_id,omitempty"`
	AcknowledgedMissingFacts []string `json:"acknowledged_missing_facts,omitempty"`
	AdministrativeState      string   `json:"administrative_state"`
	NativeExecution          string   `json:"native_execution"`
	Permission               string   `json:"permission"`
	Challenge                string   `json:"challenge"`
	ConfirmedAt              string   `json:"confirmed_at,omitempty"`
	HeldClaims               []string `json:"held_claims"`
}

func Task(challenge string, record *taskdisposition.OperatorDispositionRecord) *Response {
	response := &Response{
		AdministrativeState: "prepared", NativeExecution: "unknown", Permission: taskdisposition.OperatorPermissionSupervisorMaintenance, Challenge: challenge,
		HeldClaims: []string{"scheduler", "resource", "session", "workspace", "custody", "deletion"},
	}
	if record != nil {
		response.AdministrativeState, response.ConfirmedAt = "settled", record.ConfirmedAt
	}
	return response
}

func Inspection(challenge, id string) *Response {
	response := Task(challenge, nil)
	response.TargetKind = "inspection"
	response.OperationID = id
	response.AcknowledgedMissingFacts = []string{"scope_closure_unproven"}
	return response
}
