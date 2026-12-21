package use

// Reservation is an immutable, serial workspace usage claim. Closure is a
// separate record and never depends on native conversation resumability.
type Reservation struct {
	SchemaVersion int     `json:"schema_version"`
	WorkspaceID   string  `json:"workspace_id"`
	Sequence      uint64  `json:"sequence"`
	Subject       Subject `json:"subject"`
}

// ReservationClosed records canonical lifetime closure and capture disposition.
type ReservationClosed struct {
	SchemaVersion int    `json:"schema_version"`
	WorkspaceID   string `json:"workspace_id"`
	Sequence      uint64 `json:"sequence"`
	Disposition   string `json:"disposition"`
	CaptureID     string `json:"capture_id,omitempty"`
}

// CaptureObligation is authorized before the corresponding use can launch.
// Its typed subject prevents a verification capture being attributed to a
// provider task. The reservation, rather than conversation state, owns use.
type CaptureObligation struct {
	SchemaVersion int      `json:"schema_version"`
	WorkspaceID   string   `json:"workspace_id"`
	Sequence      uint64   `json:"sequence"`
	Subject       Subject  `json:"subject"`
	Predecessor   *Subject `json:"predecessor,omitempty"`
	BudgetNanos   int64    `json:"budget_nanos"`
}
