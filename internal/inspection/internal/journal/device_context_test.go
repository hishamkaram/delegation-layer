package journal

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestByteCwdInspectionCannotPersistBeforeRootActivation(t *testing.T) {
	store, request, binding := inspectionFixture(t)
	request.CanonicalCwd = filepath.Join(t.TempDir(), "cwd\xff")
	request.ConnectorContext = nil
	_, err := OpenOperationContext(t.Context(), store, request, binding, time.Now())
	if !errors.Is(err, task.ErrUnsupportedSchema) {
		t.Fatalf("ordinary byte inspection bypassed root fence: %v", err)
	}
	root, err := store.RootTokenContext(t.Context())
	mustInspection(t, err)
	request.ConnectorContext = &task.ConnectorContext{RootToken: root, Project: task.DirectoryIdentity{Kind: task.BytePathDirectoryBinding, Path: request.CanonicalCwd}, DevicePath: &task.DevicePathConstraint{Version: 1}}
	_, err = OpenOperationContext(t.Context(), store, request, binding, time.Now())
	if !errors.Is(err, taskdir.ErrConnectorDisabled) {
		t.Fatalf("explicit byte inspection bypassed absent feature: %v", err)
	}
	_, err = os.Stat(filepath.Join(store.Root, "inspections", request.TaskID, "request.json"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refused inspection wrote an incompatible request", err)
	}
}
