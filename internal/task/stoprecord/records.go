// Package stoprecord owns persisted stop requests, replies, observations and deadline validation.
package stoprecord

import (
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// StopRequestRecord is stored in stop/<request_id>.request.json. Its task
// budget uses the provider.start representation: a positive BudgetNanos, or
// BudgetUnlimited with BudgetNanos zero. BudgetUnlimited is omitted for finite
// budgets, preserving their earlier bytes.
type StopRequestRecord struct {
	NumericTaskID   *int64                      `json:"numeric_task_id,omitempty"`
	MetaSHA256      string                      `json:"meta_sha256,omitempty"`
	Label           string                      `json:"label,omitempty"`
	BudgetNanos     int64                       `json:"budget_nanos,omitempty"`
	BudgetUnlimited bool                        `json:"budget_unlimited,omitempty"`
	Deadline        string                      `json:"deadline,omitempty"`
	SchemaVersion   int                         `json:"schema_version"`
	RootID          string                      `json:"root_id"`
	TaskID          string                      `json:"task_id"`
	SpecSHA256      string                      `json:"spec_sha256"`
	RequestID       string                      `json:"request_id"`
	Cause           string                      `json:"cause"`
	Supervisor      supervisorref.SupervisorRef `json:"supervisor"`
	RequestedAt     string                      `json:"requested_at"`
}

// StopReplyRecord is stored in stop/<request_id>.reply.json.
type StopReplyRecord struct {
	Action        string                       `json:"action,omitempty"`
	MetaSHA256    string                       `json:"meta_sha256,omitempty"`
	Label         string                       `json:"label,omitempty"`
	Supervisor    *supervisorref.SupervisorRef `json:"supervisor,omitempty"`
	RequestSHA256 string                       `json:"request_sha256,omitempty"`
	NumericTaskID *int64                       `json:"numeric_task_id,omitempty"`
	SchemaVersion int                          `json:"schema_version"`
	RootID        string                       `json:"root_id"`
	TaskID        string                       `json:"task_id"`
	SpecSHA256    string                       `json:"spec_sha256"`
	RequestID     string                       `json:"request_id"`
	Acknowledged  bool                         `json:"acknowledged"`
	Message       string                       `json:"message"`
	RepliedAt     string                       `json:"replied_at"`
}

// StopObservedRecord is stored in stop/<request_id>.observed.json.
type StopObservedRecord struct {
	State         string                       `json:"state,omitempty"`
	MetaSHA256    string                       `json:"meta_sha256,omitempty"`
	Label         string                       `json:"label,omitempty"`
	Supervisor    *supervisorref.SupervisorRef `json:"supervisor,omitempty"`
	RequestSHA256 string                       `json:"request_sha256,omitempty"`
	NumericTaskID *int64                       `json:"numeric_task_id,omitempty"`
	SchemaVersion int                          `json:"schema_version"`
	RootID        string                       `json:"root_id"`
	TaskID        string                       `json:"task_id"`
	SpecSHA256    string                       `json:"spec_sha256"`
	RequestID     string                       `json:"request_id"`
	Terminated    bool                         `json:"terminated"`
	ObservedAt    string                       `json:"observed_at"`
}
