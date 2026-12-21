package continuation

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
)

func TestContinuationPreservesExplicitDeviceConstraint(t *testing.T) {
	predecessor := &taskconnector.ConnectorContext{RootToken: "root", Project: taskdirectory.DirectoryIdentity{Kind: taskdirectory.PathDirectoryBinding, Path: "/saved"}, DevicePath: &taskconnector.DevicePathConstraint{Version: 1}}
	inherited, err := ContinuationConnectorContext(predecessor, nil)
	if err != nil {
		t.Fatal(err)
	}
	if inherited.DevicePath == predecessor.DevicePath || inherited.DevicePath == nil || *inherited.DevicePath != *predecessor.DevicePath {
		t.Fatal("continuation did not retain detached device context")
	}
	narrowed := predecessor.Clone()
	narrowed.DevicePath = nil
	if _, err = ContinuationConnectorContext(predecessor, narrowed); !errors.Is(err, task.ErrRequestConflict) {
		t.Fatal("continuation changed immutable device constraint", err)
	}
}
