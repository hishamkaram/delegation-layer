package indexrecord_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/indexrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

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
