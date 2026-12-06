package history

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestHistoryOpenRefusesDifferentSelectedPhysicalRoot(t *testing.T) {
	selected, err := taskdir.InitStore(filepath.Join(t.TempDir(), "selected"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := selected.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	other, err := taskdir.InitStore(filepath.Join(t.TempDir(), "other"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := other.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	pin, err := selected.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	opened, err := Open(t.Context(), Options{Root: other.Root, ExpectedRoot: &pin, Registry: predicate.Default(), Environment: []string{"XDG_CACHE_HOME=" + t.TempDir()}})
	if opened != nil {
		if closeErr := opened.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if !errors.Is(err, ErrRootChanged) {
		t.Fatalf("history rebound selected Native read to another root: %v", err)
	}
}
