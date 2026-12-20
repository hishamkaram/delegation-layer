package continuationidentity

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestFailedIdentityWriteReleasesStartedRunner(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	reader, err := store.OpenTask(req.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	t.Run("invalid session", func(t *testing.T) {
		cause := Record(t, td, req.Provider, "")
		if !errors.Is(cause, recordfault.ErrIdentityMismatch) {
			t.Fatalf("invalid session did not reach identity rejection: %v", cause)
		}
		if _, err := os.Stat(filepath.Join(td.Dir, "provider.start")); err != nil {
			t.Fatalf("identity attempt did not reach provider start: %v", err)
		}
	})
	if released, err := reader.RunnerLeaseReleased(); err != nil || !released {
		t.Fatalf("failed identity write retained its runner: released=%t error=%v", released, err)
	}
}
