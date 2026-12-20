package settlement

import (
	"fmt"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Settlement is a permanent fence, including after wall-clock rollback. Both
// child-owned writes check it in their existing serialized lease transaction.
// A malformed fence faults; it never becomes permission to assume or publish.
func RequireUnsettled(tx HistoryProof, intent infrastartup.StartupIntent) error {
	var record Record
	err := tx.ReadSettlement(intent.Sequence, &record)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = record.Validate(intent); err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid startup settlement: %w", err))
	}
	return fmt.Errorf("%w: startup attempt is permanently settled", infraorigin.ErrIdentity)
}
