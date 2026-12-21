package connectorfacts

import (
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
)

// ConnectorContextObservation contains opaque identities, never filesystem paths.
type ConnectorContextObservation struct {
	ContractVersion     int                                 `json:"contract_version"`
	Features            []string                            `json:"features"`
	RootToken           string                              `json:"root_token"`
	ProjectToken        string                              `json:"project_token,omitempty"`
	WorkspaceConstraint *taskconnector.WorkspaceConstraint  `json:"workspace_constraint,omitempty"`
	DevicePath          *taskconnector.DevicePathConstraint `json:"device_path,omitempty"`
}

// New initializes the wire version and keeps empty features a list on error.
func New() ConnectorContextObservation {
	return ConnectorContextObservation{ContractVersion: 1, Features: []string{}}
}
