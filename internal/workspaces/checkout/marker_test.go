package checkout_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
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

// A directory that closed after it was checked is named as the operand.
func TestAClosedDirectoryIsNamedAndASearchableOneIsNot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind the root user")
	}
	for mode, refused := range map[os.FileMode]bool{0: true, 0o311: false} {
		work := supervisorfixturepaths.CanonicalTempDir(t)
		if err := os.Chmod(work, mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(work, 0o700); err != nil {
				t.Error(err)
			}
		})
		var operand *config.UnreachableError
		if err := workspacecheckout.RejectUnmanagedPath(work); refused != errors.As(err, &operand) || refused != (err != nil) {
			t.Errorf("%v: %v", mode, err)
		}
	}
}
