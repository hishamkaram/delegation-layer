package indexrecord_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/indexrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

// A batch that holds only stray files has no candidate, but the tasks after it
// must still be found.
func TestIndexScanContinuesPastStrayFiles(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	for _, name := range []string{".DS_Store", "._" + td.TaskID, "a.txt", "b.txt", "notes.txt"} {
		testassert.Must(t, os.WriteFile(filepath.Join(store.Root, "tasks", name), nil, 0o600))
	}
	scan, err := storefixture.ReadOnly(t, store.Root, taskdir.OpenReadOnlyStoreContext).OpenIndexScan(t.Context(), indexrecord.IndexLocal)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, scan.Close()) })
	var found []string
	empty := 0
	for done := false; !done; {
		var values []indexrecord.IndexCandidate
		values, done, err = scan.Next(t.Context(), 1)
		testassert.Must(t, err)
		if len(values) == 0 && !done {
			empty++
		}
		for _, value := range values {
			testassert.Must(t, value.Err)
			found = append(found, value.ID)
		}
	}
	if !slices.Equal(found, []string{td.TaskID}) || empty != 5 {
		t.Fatalf("found %v after %d empty batches, want the one task and 5", found, empty)
	}
}

func TestIndexScanCountsInvalidEntriesWithinBatchBudget(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	taskfixture.Prepared(t, store.RootID, store.CreateTask)
	for _, id := range []string{strings.Repeat("1", 32), strings.Repeat("2", 32), "not-an-id"} {
		testassert.Must(t, os.Mkdir(filepath.Join(store.Root, "tasks", id), 0o700))
	}
	testassert.Must(t, os.Symlink(t.TempDir(), filepath.Join(store.Root, "tasks", strings.Repeat("3", 32))))
	reader := storefixture.ReadOnly(t, store.Root, taskdir.OpenReadOnlyStoreContext)
	scan, err := reader.OpenIndexScan(t.Context(), indexrecord.IndexLocal)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, scan.Close()) })
	var total, faults int
	for {
		values, done, scanErr := scan.Next(t.Context(), 2)
		testassert.Must(t, scanErr)
		if len(values) > 2 {
			t.Fatalf("batch exceeded entry budget: %d", len(values))
		}
		total += len(values)
		for _, value := range values {
			if value.Err != nil {
				faults++
			}
		}
		if done {
			break
		}
	}
	if total != 5 || faults != 2 {
		t.Fatalf("entries=%d faults=%d; want 5/2", total, faults)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err = scan.Next(ctx, 2); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled enumeration = %v", err)
	}
}
