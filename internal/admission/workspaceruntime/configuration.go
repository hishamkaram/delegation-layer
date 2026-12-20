package workspaceruntime

import (
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
)

type workspaceRuntime struct {
	configuration supervisorconfiguration.AdmissionOptions
}

// NewWorkspaceRuntime composes supervisor operations with admission's stage errors.
// Configuration is private and copied; the returned value has no mutable owner state.
func NewWorkspaceRuntime(configuration supervisorconfiguration.AdmissionOptions) workspaceRuntime {
	return workspaceRuntime{configuration: configuration}
}
