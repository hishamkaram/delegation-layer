package faultrecord

// FaultRecord is stored in faults/<random_id>.json.
type FaultRecord struct {
	SchemaVersion int    `json:"schema_version"`
	RootID        string `json:"root_id"`
	TaskID        string `json:"task_id"`
	FaultID       string `json:"fault_id"`
	Message       string `json:"message"`
	RecordedAt    string `json:"recorded_at"`
}
