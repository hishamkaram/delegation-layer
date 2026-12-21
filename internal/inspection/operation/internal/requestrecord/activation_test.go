package requestrecord_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestByteCwdInspectionCannotPersistBeforeRootActivation(t *testing.T) {
	store, request, binding := opfixture.New(t)
	request.CanonicalCwd = filepath.Join(t.TempDir(), "cwd\xff")
	request.ConnectorContext = nil
	_, err := opjournal.OpenOperationContext(t.Context(), store, request, binding, time.Now())
	if !errors.Is(err, taskfault.ErrUnsupportedSchema) {
		t.Fatalf("ordinary byte inspection bypassed root fence: %v", err)
	}
	root, err := store.RootTokenContext(t.Context())
	opfixture.Must(t, err)
	request.ConnectorContext = &taskconnector.ConnectorContext{RootToken: root, Project: taskdirectory.DirectoryIdentity{Kind: taskdirectory.BytePathDirectoryBinding, Path: request.CanonicalCwd}, DevicePath: &taskconnector.DevicePathConstraint{Version: 1}}
	_, err = opjournal.OpenOperationContext(t.Context(), store, request, binding, time.Now())
	if !errors.Is(err, taskdir.ErrConnectorDisabled) {
		t.Fatalf("explicit byte inspection bypassed absent feature: %v", err)
	}
	_, err = os.Stat(filepath.Join(store.Root, "inspections", request.TaskID, "request.json"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refused inspection wrote an incompatible request", err)
	}
}
