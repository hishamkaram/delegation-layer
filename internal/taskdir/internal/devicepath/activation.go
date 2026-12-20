package devicepath

import (
	"fmt"
	"unicode/utf8"

	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// ActivationRequired enforces the byte-cwd contract for new tasks before any store lookup.
func ActivationRequired(request *taskspec.TaskRecord) (bool, error) {
	if !utf8.ValidString(request.CanonicalCwd) && (request.ConnectorContext == nil || request.ConnectorContext.DevicePath == nil || request.ConnectorContext.Project.Kind != taskdirectory.BytePathDirectoryBinding) {
		return false, fmt.Errorf("%w: byte cwd requires explicit device path context and root activation", taskfault.ErrUnsupportedSchema)
	}
	return request.ConnectorContext != nil && request.ConnectorContext.DevicePath != nil, nil
}

// Constraint returns a fresh binding for this explicit device-path selection.
func Constraint() *taskconnector.DevicePathConstraint {
	return &taskconnector.DevicePathConstraint{Version: 1}
}
