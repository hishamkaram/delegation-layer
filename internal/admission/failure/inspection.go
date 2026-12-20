package failure

import (
	"errors"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// annotateMissingInspectionStage gives a missing-file failure a fixed stage
// without exposing paths, records, or native diagnostics. The original error
// remains wrapped so callers can still classify errors.Is(os.ErrNotExist).
func AnnotateMissingInspectionStage(stage string, err error) error {
	if err == nil || !prooferr.DecisionIs(err, os.ErrNotExist) {
		return err
	}
	return fmt.Errorf("inspection %s: %w", stage, err)
}

// errInspectionWorkerUnavailable is the only failure returned by the worker.
// Inspection diagnostics can include native or provider-sensitive details, so
// neither those details nor supervisor command errors cross this boundary.
var ErrInspectionWorkerUnavailable = errors.New("native inspection unavailable")
