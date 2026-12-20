package observationindex_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestIndexRemoteObservationNamesRetainOnlyNewestGenerations(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	id := strings.Repeat("a", 32)
	directory := filepath.Join(store.Root, "remote-refs", id)
	testassert.Must(t, os.MkdirAll(directory, 0o700))
	for _, name := range []string{"intent.json", "observation-00000000000000000001.json", "observation-00000000000000000003.json", "observation-00000000000000000002.json"} {
		testassert.Must(t, os.WriteFile(filepath.Join(directory, name), []byte("{}"), 0o600))
	}
	reader := storefixture.ReadOnly(t, store.Root, taskdir.OpenReadOnlyStoreContext)
	names, err := reader.RemoteIndexObservationNames(t.Context(), id)
	testassert.Must(t, err)
	if len(names) != 2 || names[0] != "observation-00000000000000000003.json" || names[1] != "observation-00000000000000000002.json" {
		t.Fatalf("wrong retained generations: %v", names)
	}
}
