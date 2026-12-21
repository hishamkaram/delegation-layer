package testsupport

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"
)

func CanonicalTemp(t *testing.T) string {
	t.Helper()
	return PinnedTemp(t, nil).Path()
}

// PinnedTemp registers final cleanup on the test that owns the last retry.
func PinnedTemp(t *testing.T, retained *bool) *fixturepath.Directory {
	t.Helper()
	// Leave room for the longer successor and recovery socket names.
	dir, err := socketfixture.Acquire("py-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		keep := retained != nil && *retained
		if keep {
			t.Logf("retained private supervisor fixture after unresolved closure: %s", dir.Path())
		}
		if cleanupErr := dir.Finish(!keep); cleanupErr != nil {
			t.Error(cleanupErr)
		}
	})
	return dir
}
