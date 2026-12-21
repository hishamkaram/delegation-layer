package checkout_test

import (
	"os"
	"path/filepath"
	"testing"

	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	workspacecheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
)

func TestOrdinaryDispatchRejectsOwnedWorkspaceMarker(t *testing.T) {
	source := supervisorfixturepaths.CanonicalTempDir(t)
	if err := os.Symlink("/fixture/state/workspaces/id", filepath.Join(source, ".delegate-workspace")); err != nil {
		t.Fatal(err)
	}
	if err := workspacecheckout.RejectUnmanagedPath(source); err == nil {
		t.Fatal("managed checkout bypassed owning-root coordination")
	}
}
