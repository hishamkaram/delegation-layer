// Package connectorselect projects and matches immutable connector evidence.
package connectorselect

import (
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskpermission "github.com/hishamkaram/delegation-layer/internal/task/permission"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Receipt derives immutable correlation directly from canonical task.json.
type Receipt struct {
	ExecutionOptions    ExecutionOptions                    `json:"execution_options"`
	RootToken           string                              `json:"root_token"`
	ProjectToken        string                              `json:"project_token"`
	WorkspaceConstraint *taskconnector.WorkspaceConstraint  `json:"workspace_constraint,omitempty"`
	DevicePath          *taskconnector.DevicePathConstraint `json:"device_path,omitempty"`
	TaskID              string                              `json:"task_id"`
	Origin              taskorigin.GatewayOrigin            `json:"origin"`
	SpecSHA256          string                              `json:"spec_sha256"`
	BriefSHA256         string                              `json:"brief_sha256"`
}

// Project derives a receipt from a validated request and its canonical byte
// digest. It neither observes the current project nor grants mutation authority.
func Project(request taskspec.TaskRecord, specSHA256 string) (*Receipt, error) {
	if request.Origin == nil || request.ConnectorContext == nil {
		return nil, task.ErrRequestConflict
	}
	project, err := projecttoken.Encode(request.ConnectorContext.Project)
	if err != nil {
		return nil, err
	}
	return &Receipt{
		ExecutionOptions:    executionOptions(request),
		RootToken:           request.ConnectorContext.RootToken,
		ProjectToken:        project,
		WorkspaceConstraint: request.ConnectorContext.WorkspaceConstraint.Clone(),
		DevicePath:          request.ConnectorContext.DevicePath.Clone(),
		TaskID:              request.TaskID,
		Origin:              *request.Origin,
		SpecSHA256:          specSHA256,
		BriefSHA256:         request.BriefSHA256,
	}, nil
}

type SelectionKind string

const (
	SelectionExplicit      SelectionKind = "explicit"
	SelectionNativeDefault SelectionKind = "native_default"
)

type RequestedSelection struct {
	Kind  SelectionKind `json:"kind"`
	Value string        `json:"value,omitempty"`
}

type ExecutionOptions struct {
	Provider          string                           `json:"provider"`
	Permission        string                           `json:"permission"`
	Interactive       bool                             `json:"interactive,omitempty"`
	PermissionIntent  *taskpermission.PermissionIntent `json:"permission_intent,omitempty"`
	BudgetNanoseconds int64                            `json:"budget_nanoseconds"`
	BudgetUnlimited   bool                             `json:"budget_unlimited,omitempty"`
	Model             RequestedSelection               `json:"model"`
	Effort            RequestedSelection               `json:"effort"`
}

func requestedSelection(value string) RequestedSelection {
	if value == "" {
		return RequestedSelection{Kind: SelectionNativeDefault}
	}
	return RequestedSelection{Kind: SelectionExplicit, Value: value}
}

func executionOptions(request taskspec.TaskRecord) ExecutionOptions {
	return ExecutionOptions{
		Provider:          request.Provider,
		Permission:        request.Mode,
		Interactive:       request.RequestedConfig.Interactive,
		PermissionIntent:  request.RequestedConfig.ClonePermissionIntent(),
		BudgetNanoseconds: request.BudgetNanos,
		BudgetUnlimited:   request.RequestedConfig.Budget == policy.UnlimitedBudget,
		Model:             requestedSelection(request.RequestedConfig.Model),
		Effort:            requestedSelection(request.RequestedConfig.Effort),
	}
}
