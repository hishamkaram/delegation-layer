package history

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/indexrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementtest"
)

func (f sourceFixture) retire(t *testing.T, id string) {
	t.Helper()
	td, err := f.store.OpenTask(id)
	require(t, err)
	retirementtest.Retire(t, f.store, td)
}

// A task listed by enumeration and retired before its metadata read is
// absent, not a source fault; an unrecorded disappearance stays a fault.
func TestCatalogScanTreatsTaskRetiredAfterListingAsAbsent(t *testing.T) {
	f := newSource(t)
	retired := f.task(t, 1, "2026-01-01T00:00:00Z")
	vanished := f.task(t, 2, "2026-01-02T00:00:00Z")
	c := openCatalog(t, f.options)
	f.retire(t, retired)
	require(t, os.Rename(filepath.Join(f.store.Root, "tasks", vanished), filepath.Join(t.TempDir(), "moved")))
	batch, _, invalid := c.readMetadataBatch(t.Context(), indexrecord.IndexLocal, []indexrecord.IndexCandidate{{ID: retired}, {ID: vanished}})
	if invalid != 0 || len(batch) != 1 || batch[0].TaskID != vanished || batch[0].Fault == "" {
		t.Fatalf("metadata batch = %+v, want only the unrecorded vanished task as a fault", batch)
	}
}

func TestCatalogObservationRefreshDropsRetiredTask(t *testing.T) {
	f := newSource(t)
	retired := f.task(t, 1, "2026-01-01T00:00:00Z")
	kept := f.task(t, 2, "2026-01-02T00:00:00Z")
	c := openCatalog(t, f.options)
	_, err := c.Scan(t.Context())
	require(t, err)
	f.retire(t, retired)
	_, err = c.RefreshObservations(t.Context(), 10)
	require(t, err)
	page, err := c.Query(t.Context(), Query{})
	require(t, err)
	if len(page.Rows) != 1 || page.Rows[0].TaskID != kept {
		t.Fatalf("observation refresh rows = %+v, want only %s", page.Rows, kept)
	}
}
