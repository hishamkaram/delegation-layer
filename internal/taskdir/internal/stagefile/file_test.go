package stagefile_test

import (
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
)

func TestFailedBarrierConsumesStage(t *testing.T) {
	for _, fault := range []stagefixture.Failure{stagefixture.Barrier, stagefixture.Close} {
		f, err := os.CreateTemp(t.TempDir(), "stage")
		if err != nil {
			t.Fatal(err)
		}
		if err = stagefile.BarrierAndClose(f, "record", stagefixture.Inject(fault)); err == nil || errors.Is(err, os.ErrClosed) {
			t.Errorf("fault %d lost or second close reported: %v", fault, err)
		}
		if _, err = f.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Errorf("fault %d left stage open: stat=%v, cleanup=%v", fault, err, f.Close())
		}
	}
}
