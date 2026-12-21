package commandinput

import (
	"time"

	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
)

const DefaultConnectorControlTimeout = 30 * time.Second

// ConnectorArguments are requested guard/control values, never authority.
type ConnectorArguments struct {
	ObserveOnly                bool
	IncludeNativeFeatures      bool
	ControlTimeout             time.Duration
	Action                     string
	ExpectedRoot               string
	ExpectedProject            string
	ExpectedProjectSHA256      string
	SuccessorOriginFile        string
	ExpectedWorkspace          string
	RelativeProject            string
	WorkspaceConstrained       bool
	IncludeWorkspaceConstraint bool
	IncludeExecutionAssurance  bool
	OriginFile                 string
	ExpectedSpecSHA256         string
	OutputFile                 string
	DescriptorFile             string
	ResumeAdmission            bool
	FenceIfAbsent              bool
	FenceUnattributedPartial   bool
	OfflineCutoverConfirmed    bool
	GatewayID                  string
	RecoveryID                 string
	ExpectedGeneration         string
	Generation                 string
	CompletenessReceipt        string
	Cursor                     string
	Limit                      int
	Offset                     int64
	ResultLimit                int64
}

func (c ConnectorArguments) HasGuards() bool {
	return c.ExpectedRoot != "" || c.ExpectedProjectSHA256 != "" || c.SuccessorOriginFile != "" || c.ExpectedProject != "" || c.OriginFile != "" || c.ExpectedSpecSHA256 != "" || c.ExpectedWorkspace != "" || c.RelativeProject != ""
}

func (c ConnectorArguments) Workspace() *taskconnector.WorkspaceConstraint {
	if c.ExpectedWorkspace == "" && c.RelativeProject == "" {
		return nil
	}
	return &taskconnector.WorkspaceConstraint{Token: c.ExpectedWorkspace, RelativeProject: c.RelativeProject}
}
