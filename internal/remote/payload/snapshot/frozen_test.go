package snapshot

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/bytejournal"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestResumeFreezeRefusesLinkedSourceAfterManifest(t *testing.T) {
	ctx := transferbudget.Context(t)
	store := supervisorfixtureinspection.NewInspectionStore(t)
	id := strings.Repeat("d", 32)
	source := t.TempDir()
	input := filepath.Join(source, "input")
	if err := os.WriteFile(input, []byte("corrected"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(source)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := store.OpenRemoteReferenceContext(ctx, id, true)
	if err != nil {
		t.Fatal(errors.Join(err, root.Close()))
	}
	// Persist exactly the production manifest, stopping before any stage exists.
	err = journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if _, layoutErr := bytejournal.SnapshotLayout(tx, true); layoutErr != nil {
			return layoutErr
		}
		_, manifestErr := snapshotManifest(ctx, tx, root, []string{"input"})
		return manifestErr
	})
	if err = errors.Join(err, journal.Close(), root.Close()); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(source, "alias")
	if err = os.Link(input, alias); err != nil {
		t.Fatal(err)
	}
	manifest, snapshot, err := PrepareSnapshot(ctx, store, id, source, []string{"input"})
	if err == nil || snapshot != nil || len(manifest.Entries) != 0 {
		t.Fatalf("resumed freeze accepted linked input: manifest=%+v snapshot=%v err=%v", manifest, snapshot, errors.Join(err, closeRoot(snapshot)))
	}
	if _, err = os.Stat(filepath.Join(store.Root, "remote-refs", id, "frozen.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("frozen receipt after invalid input: %v", err)
	}
	if err = os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	assertCorrectedSnapshot(t, store, id, source)
}
