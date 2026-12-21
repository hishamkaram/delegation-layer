package creationstage

import (
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Keep established error classifications and messages intact while adding a
// fixed stage to otherwise opaque missing-file failures during initialization.
func Annotate(stage string, err error) error {
	if !prooferr.DecisionIs(err, os.ErrNotExist) {
		return err
	}
	return fmt.Errorf("%s: %w", stage, err)
}
