package launch

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func TestLaunchReferencesRejectInvalidValues(t *testing.T) {
	if _, err := NewLaunchRef(0, "linux:1", 0); !errors.Is(err, scopeerr.ErrInvalidLaunchRef) {
		t.Fatalf("invalid launch PID error = %v, want ErrInvalidLaunchRef", err)
	}
	if _, err := NewLaunchRef(1, "", 0); !errors.Is(err, scopeerr.ErrInvalidLaunchRef) {
		t.Fatalf("empty launch token error = %v, want ErrInvalidLaunchRef", err)
	}
	if _, err := NewLaunchRef(1, "linux:1", -1); !errors.Is(err, scopeerr.ErrInvalidLaunchRef) {
		t.Fatalf("negative launch PGID error = %v, want ErrInvalidLaunchRef", err)
	}
}
