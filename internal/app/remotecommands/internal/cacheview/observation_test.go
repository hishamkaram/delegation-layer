package cacheview

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/testsupport/referencefixture"
)

func TestRemoteCacheReadFailureIsOnlyDiagnostic(t *testing.T) {
	reference, store := referencefixture.New(t)
	journal, err := store.OpenRemoteReferenceContext(t.Context(), strings.Repeat("a", 32), false)
	if err != nil {
		t.Fatal(err)
	}
	_, putErr := journal.PutContext(t.Context(), "observation-00000000000000000001.json", map[string]string{"corrupt": "cache"})
	if closeErr := journal.Close(); putErr != nil || closeErr != nil {
		t.Fatalf("seed cache: %v %v", putErr, closeErr)
	}
	cached, diagnostics := Refresh(t.Context(), reference, nil, nil)
	if cached != nil || len(diagnostics) != 1 || diagnostics[0] != "observation_cache_unavailable" {
		t.Fatalf("optional cache changed operation result: %+v %+v", cached, diagnostics)
	}
}
