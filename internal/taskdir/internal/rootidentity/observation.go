package rootidentity

import (
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/privatestat"
	"golang.org/x/sys/unix"
)

// ObservationError separates a failure to observe the root's pathname by
// its origin. A pathname that no longer names anything no longer identifies
// the pinned directory: an identity mismatch with its native cause. Any other
// failure decided nothing about identity and keeps its native cause alone,
// so an acting caller can mark it with ControlTransaction.IndependentNative.
func ObservationError(err error) error {
	observed := fmt.Errorf("observe store root: %w", err)
	if task.RecordAbsent(err) {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, observed)
	}
	return observed
}

func Mismatch(pinned, visible *unix.Stat_t) bool {
	return pinned.Ino == 0 || visible.Ino == 0 ||
		privatestat.Check(pinned, os.Geteuid(), true) != privatestat.Accepted ||
		privatestat.Check(visible, os.Geteuid(), true) != privatestat.Accepted ||
		pinned.Dev != visible.Dev || pinned.Ino != visible.Ino
}
