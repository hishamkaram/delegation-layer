package stageoutcome

import (
	"errors"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"golang.org/x/sys/unix"
)

// Only a destination link collision, never a reader, injector or deferred
// unlock error reporting EEXIST, permits winner reconciliation.
var errStageCollision = fmt.Errorf("link destination: %w", unix.EEXIST)

func LinkError(err error) error {
	if errors.Is(err, os.ErrExist) {
		return errStageCollision
	}
	return err
}

func Collision(err error) bool {
	return errors.Is(err, errStageCollision)
}

// Winner permits reconciliation after a link collision unless cleanup left durability uncertain.
func Winner(commitErr, cleanupErr error) bool {
	return Collision(commitErr) && !errors.Is(cleanupErr, prooferr.ErrUncertainDurability)
}

// Cleanup labels an orphaned stage without hiding the unlink failure.
func Cleanup(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", task.ErrStageCleanup, err)
}
