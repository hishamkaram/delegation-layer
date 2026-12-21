package publicationfixture

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// BlockDirectoryBarrier fails the directory barrier natively. The
// barrier opens base for reading; record reads, links, renames and unlinks need
// only search and write permission, so every other store operation still runs.
// A record that is visible while this holds is exactly a record whose
// publisher stopped before its barrier.
func BlockDirectoryBarrier(t *testing.T, base string) (unblock func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("a superuser opens an unreadable directory, so its barrier cannot be failed natively")
	}
	info, err := os.Stat(base)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(base, 0o300); err != nil {
		t.Fatal(err)
	}
	blocked := true
	unblock = func() {
		if !blocked {
			return
		}
		blocked = false
		if err := os.Chmod(base, info.Mode().Perm()); err != nil {
			t.Errorf("restore private supervisor directory permissions: %v", err)
		}
	}
	t.Cleanup(unblock)
	return unblock
}

func AssertUnacknowledged(t *testing.T, operation string, err error) {
	t.Helper()
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, protocol.ErrConfiguration) {
		t.Fatalf("%s acted on a visible record whose directory barrier failed: %v", operation, err)
	}
}

func AssertNoStageResidue(t *testing.T, base string) {
	t.Helper()
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), recordfile.StagePrefix) || strings.HasPrefix(entry.Name(), ".pueue.yml-") {
			t.Fatalf("losing stage %s survived its failed barrier", entry.Name())
		}
	}
}
