package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestInitializeConnectorStoreCreateOnlyAndConcurrent(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			store, err := InitializeConnectorStoreContext(t.Context(), root, predicate.Default(), true)
			if err == nil {
				err = store.Close()
			}
			results <- err
		})
	}
	wg.Wait()
	close(results)
	var successes, conflicts int
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, os.ErrExist) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes=%d conflicts=%d", successes, conflicts)
	}
	reader, err := OpenReadOnlyStoreContext(t.Context(), root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	observed, err := reader.InspectConnectorContext(t.Context(), "")
	testassert.Must(t, err)
	if !slices.Contains(observed.Features, rootfeature.WorkspaceConstrainedConnectorFeature) {
		t.Fatalf("missing feature: %+v", observed)
	}
	if _, err = os.Stat(filepath.Join(root, namespaceMutationLockName)); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "pueue")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected runtime initialization: %v", err)
	}
	before, err := os.ReadFile(filepath.Join(root, "root.json"))
	testassert.Must(t, err)
	if _, err = InitializeConnectorStoreContext(t.Context(), root, predicate.Default(), true); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing root adopted: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(root, "root.json"))
	testassert.Must(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("existing root mutated")
	}
}
