package snapshot_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputmanifest"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/transferfixture"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remotetombstone "github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
)

// A resumed preparation reads its frozen record after the manifest's proof; a
// frozen record of another manifest is refused only once that read is proven.
func TestSnapshotFreezeMismatchIsReportedOnlyOnceItsReadIsProven(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, id := transferfixture.SentOrigin(t)
	record := filepath.Join(store.Root, "remote-refs", id, "frozen.json")
	journal, err := remotetombstone.OpenJournal(ctx, store, id, remotedata.Origin, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(record); err == nil {
		_, err = journal.PutContext(ctx, "frozen.json", inputmanifest.Start{SHA256: strings.Repeat("f", 64), Count: 1})
	}
	if err = errors.Join(err, journal.Close()); err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	if err = os.WriteFile(filepath.Join(source, "input"), []byte("frozen bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	prooffixture.AssertLastReadMismatch(t, store, filepath.Dir(record), func() error {
		_, prepared, prepareErr := remotesnapshot.PrepareSnapshot(ctx, store, id, source, []string{"input"})
		if prepared != nil {
			t.Errorf("preparation returned a snapshot beside its refusal %v", prepareErr)
			if closeErr := prepared.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
		return prepareErr
	})
}
