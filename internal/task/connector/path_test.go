package connector_test

import (
	"path/filepath"
	"strings"
	"testing"

	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestLocalPathConnectorContextAllowsNoGatewayOrigin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project")
	record := taskspec.TaskRecord{CanonicalCwd: path, ConnectorContext: &taskconnector.ConnectorContext{RootToken: strings.Repeat("a", 64), Project: taskdirectory.DirectoryIdentity{Kind: taskdirectory.PathDirectoryBinding, Path: path}}}
	if err := record.ConnectorContext.Validate(record.Origin, record.CanonicalCwd); err != nil {
		t.Fatal("local path context rejected:", err)
	}
	record.Origin = &taskorigin.GatewayOrigin{}
	if err := record.ConnectorContext.Validate(record.Origin, record.CanonicalCwd); err == nil {
		t.Fatal("path binding bypassed validation of a supplied origin")
	}
	record.Origin = nil
	record.ConnectorContext.Project = taskdirectory.DirectoryIdentity{Path: path, Device: 7, Inode: 19}
	if err := record.ConnectorContext.Validate(record.Origin, record.CanonicalCwd); err == nil {
		t.Fatal("legacy context no longer requires Gateway origin")
	}
}
