package descendant

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/testsupport/configfixture"
)

// A detached child cannot use parent-owned copy goroutines. The missing
// directory makes a launch before stream validation fail without forking.
func TestParentExitRequiresInheritableFilesBeforeStaging(t *testing.T) {
	for _, pair := range []struct{ out, err io.Writer }{
		{io.Discard, os.Stderr}, {os.Stdout, io.Discard}, {(*os.File)(nil), os.Stderr},
	} {
		cfg := configfixture.New(filepath.Join(t.TempDir(), "missing"), "parent_exit")
		pid, err := Start(cfg, pair.out, pair.err, func(int) error {
			t.Fatal("attempted publication for invalid child streams")
			return nil
		})
		if pid != 0 || !errors.Is(err, os.ErrInvalid) {
			t.Fatalf("expected invalid streams before child setup: pid=%d err=%v", pid, err)
		}
	}
}
