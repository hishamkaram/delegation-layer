package release

// ReleaseAction authorizes a Lead-requested capture and subsequent removal.
// It is not the release commit: a failed normal capture leaves use available.
type ReleaseAction struct {
	SchemaVersion int    `json:"schema_version"`
	WorkspaceID   string `json:"workspace_id"`
	ID            string `json:"id"`
	Discard       bool   `json:"discard"`
	BudgetNanos   int64  `json:"budget_nanos"`
}

type ReleaseRecord struct {
	SchemaVersion int    `json:"schema_version"`
	WorkspaceID   string `json:"workspace_id"`
	OperationID   string `json:"operation_id"`
	Discard       bool   `json:"discard"`
}

// RemovedRecord is an immutable success fact published only after the
// coordinator has completed and verified the exact Git removal.
type RemovedRecord struct {
	SchemaVersion int    `json:"schema_version"`
	WorkspaceID   string `json:"workspace_id"`
	OperationID   string `json:"operation_id"`
}
