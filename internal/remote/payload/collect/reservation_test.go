package collect

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// A pending reservation of another destination refuses this download only
// once the reservation is proven.
func TestDownloadReservationMismatchIsReportedOnlyOnceProven(t *testing.T) {
	ctx := transferbudget.Context(t)
	fixture := newDownloadProofFixture(t)
	canonical, err := filepath.EvalSymlinks(fixture.out)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(canonical))
	other := remoteDownloadReservation{Path: canonical, Destination: remoteprotocol.Identity{RootID: strings.Repeat("d", 32)}, TaskID: fixture.intent.TaskID}
	if _, err = fixture.journal.PutContext(ctx, "pending-download-"+hex.EncodeToString(hash[:16])+".json", other); err != nil {
		t.Fatal(err)
	}
	prooffixture.AssertVerdict(t, fixture.store, filepath.Join(fixture.store.Root, "remote-refs", fixture.intent.TaskID), taskfault.ErrIdentityMismatch, func() error {
		return fixture.open(t)
	})
	if _, statErr := fixture.parent.Lstat(fixture.intent.TaskID); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("download directory created over another destination's reservation: %v", statErr)
	}
}
