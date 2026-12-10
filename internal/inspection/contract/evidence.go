package contract

import (
	"encoding/json"
)

// ResultReason is deliberately closed: native errors and arbitrary diagnostics
// cannot be substituted into persisted inspection evidence.
type ResultReason string

const (
	ResultEligible    ResultReason = "eligible"
	ResultUnavailable ResultReason = "unavailable"
	ResultExpired     ResultReason = "deadline-expired"
)

// RefusalReason is the closed vocabulary of request-level refusals a worker
// observed before it could inspect the provider. It never replaces the
// result's closed ResultReason; a refusal is valid only beside a completed
// unavailable result for the same request.
type RefusalReason string

const (
	// RefusalPredecessorPruned records that the worker found the immediate
	// predecessor of a prospective continuation retired by task retention.
	RefusalPredecessorPruned RefusalReason = "predecessor-pruned"
)

// RefusalRecord is the create-once worker observation of a request-level
// refusal. It is written in the same control transaction as, and before, the
// unavailable result and completion records.
type RefusalRecord struct {
	SchemaVersion     int           `json:"schema_version"`
	RequestSHA256     string        `json:"request_sha256"`
	Reason            RefusalReason `json:"reason"`
	PredecessorTaskID string        `json:"predecessor_task_id"`
}

type ReceiptRecord struct {
	SchemaVersion int    `json:"schema_version"`
	RequestSHA256 string `json:"request_sha256"`
	NumericTaskID *int64 `json:"numeric_task_id"`
}

type ResultRecord struct {
	SchemaVersion int                        `json:"schema_version"`
	RequestSHA256 string                     `json:"request_sha256"`
	Reason        ResultReason               `json:"reason"`
	Facts         map[string]json.RawMessage `json:"facts"`
}

// CompletionRecord proves completed local inspection work, not supervisor
// termination. Eligibility also requires the exact worker's successful exit.
type CompletionRecord struct {
	SchemaVersion int    `json:"schema_version"`
	RequestSHA256 string `json:"request_sha256"`
	ResultSHA256  string `json:"result_sha256"`
	CompletedAt   string `json:"completed_at"`
	NativeExit    string `json:"native_exit"`
}
