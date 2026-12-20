package taskcreation

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// annotateMissingDispatchStage adds only a fixed operation label to an
// otherwise opaque missing-file error. This keeps errors.Is(os.ErrNotExist)
// behavior intact while making the failing admission boundary diagnosable;
// no path, record bytes, or native diagnostic is included.
func annotateMissingDispatchStage(stage string, err error) error {
	if !task.RecordAbsent(err) {
		return err
	}
	return fmt.Errorf("dispatch %s: %w", stage, err)
}
