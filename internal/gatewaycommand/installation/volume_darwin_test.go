package installation_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/installation"
	"golang.org/x/sys/unix"
)

// A Gateway created before the first task has no supervisor binding or
// startup history. Its checked profile is the only saved Native preimage.
func TestGatewayPreservesRootBeforeFirstTask(t *testing.T) {
	ctx, c, deps := manualFixture(t)
	root := c.Local.DelegateRoot
	s, err := installation.Inspect(ctx, root, "", deps.Executable, deps)
	if err != nil {
		t.Fatal(err)
	}
	receipt := filepath.Join(root, "upgrade-origin.json")
	token := c.Local.DelegateRootContext
	c.Local.DelegateRootContext = "different"
	if err = s.PreserveOrigin(ctx, deps); !errors.Is(err, installation.RootChangedError{}) {
		t.Fatalf("wrong context: %v", err)
	}
	if _, err = os.Stat(receipt); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mismatch created a proof: %v", err)
	}
	c.Local.DelegateRootContext = token
	if err = s.PreserveOrigin(t.Context(), deps); err != nil {
		t.Fatal(err)
	}
	var fs unix.Statfs_t
	if err = unix.Statfs(root, &fs); err != nil {
		t.Fatal(err)
	}
	if unix.ByteSliceToString(fs.Mntonname[:]) == "/System/Volumes/Data" && unix.ByteSliceToString(fs.Fstypename[:]) == "apfs" {
		if _, err = os.Stat(receipt); err != nil {
			t.Fatal("missing Data volume proof", err)
		}
	} else if _, err = os.Stat(receipt); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unsupported mount got a proof: %v", err)
	}
	if err = s.CheckSource(ctx, deps, deps.Executable); err != nil {
		t.Fatal(err)
	}
	if c.changed != 0 {
		t.Fatal("preparation rewrote the profile")
	}
}
