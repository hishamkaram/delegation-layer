package instanceprobe_test

import (
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instanceprobe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/leasefixture"
)

func TestOwnerStopLeaseProbeDoesNotCreateOrTreatAbsenceAsFree(t *testing.T) {
	path := leasefixture.Path(t)
	called := false
	err := instanceprobe.Observe(t.Context(), path, func() error { called = true; return nil })
	if called || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing lease became free: observed=%t error=%v", called, err)
	}
	if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive probe created an election inode: %v", err)
	}
}
