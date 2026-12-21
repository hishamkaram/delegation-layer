package connectorrequest

import (
	"context"
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"

	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Match(a commandinput.Values, origin *taskorigin.GatewayOrigin, receipt connectorselect.Receipt) error {
	if !WorkspaceMatches(a, receipt.WorkspaceConstraint) {
		return task.ErrRequestConflict
	}
	return Selection(a, origin).MatchReceipt(receipt)
}

func Selection(a commandinput.Values, origin *taskorigin.GatewayOrigin) connectorselect.TaskSelection {
	return connectorselect.TaskSelection{
		RootToken: a.Connector.ExpectedRoot, ProjectToken: a.Connector.ExpectedProject,
		ProjectSHA256: a.Connector.ExpectedProjectSHA256, SpecSHA256: a.Connector.ExpectedSpecSHA256,
		Origin: origin, WorkspaceConstraint: a.Connector.Workspace(),
		DevicePath: connectorDevicePath(a),
	}
}

func WorkspaceMatches(a commandinput.Values, frozen *taskconnector.WorkspaceConstraint) bool {
	expected := a.Connector.Workspace()
	if expected == nil && a.Command != "dispatch" && !a.Connector.ResumeAdmission {
		return true
	}
	return reflect.DeepEqual(frozen, expected)
}

func connectorDevicePath(a commandinput.Values) *taskconnector.DevicePathConstraint {
	if a.NativeAccess.DevicePath {
		return &taskconnector.DevicePathConstraint{Version: 1}
	}
	return nil
}

func Retain(ctx context.Context, a commandinput.Values, store *taskdir.Store) (*taskdir.ConnectorContextLease, error) {
	if a.NativeAccess.DevicePath {
		return store.RetainDevicePathConnectorContext(ctx, a.Connector.ExpectedRoot, a.Connector.ExpectedProject)
	}
	return store.RetainWorkspaceConnectorContext(ctx, a.Connector.ExpectedRoot, a.Connector.ExpectedProject, a.Connector.Workspace())
}

func Mutation(a commandinput.Values) bool {
	if a.Command == "context" {
		return a.Connector.Action == "enable-connector"
	}
	if a.Command == "origin" {
		return a.Connector.Action != "inventory"
	}
	return a.Command == "resolve" && (a.Connector.FenceIfAbsent || a.Connector.FenceUnattributedPartial || a.Connector.ResumeAdmission)
}
