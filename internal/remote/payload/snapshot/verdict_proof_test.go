package snapshot

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputmanifest"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	remotetombstone "github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// A frozen record that does not match its manifest refuses the snapshot only
// once the records are proven.
func TestSnapshotFreezeMismatchIsReportedOnlyOnceProven(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	id := strings.Repeat("a", 32)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "input"), []byte("frozen bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, snapshot, err := PrepareSnapshot(ctx, store, id, source, []string{"input"})
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(snapshot.Close(), os.Remove(filepath.Join(store.Root, "remote-refs", id, "frozen.json"))); err != nil {
		t.Fatal(err)
	}
	journal, err := remotetombstone.OpenJournal(ctx, store, id, remotedata.Origin, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = journal.PutContext(ctx, "frozen.json", inputmanifest.Start{SHA256: strings.Repeat("f", 64), Count: 1})
	if err = errors.Join(err, journal.Close()); err != nil {
		t.Fatal(err)
	}
	prooffixture.AssertReferenceVerdict(t, store, id, taskfault.ErrIdentityMismatch, func() error {
		_, loaded, loadErr := LoadSnapshot(ctx, store, id)
		if loaded != nil {
			t.Errorf("load returned a snapshot beside its refusal %v", loadErr)
			if closeErr := loaded.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
		return loadErr
	})
}
