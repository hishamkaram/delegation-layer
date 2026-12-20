package settlement

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/nativeproof"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// HistoryProof keeps predecessor reads and verdicts on the caller's
// transaction. It conveys no writer, finalization, or lock authority.
type HistoryProof interface {
	ReadSettlement(sequence uint64, out *Record) error
	Native() nativeproof.Observations
	Refuse(error) error
}

// Prior startup history is reobserved without rewriting its original settlement.
// The caller's transaction pins the records; only same-boot process facts are probed.
func ReobserveSettlement(ctx context.Context, tx HistoryProof, reader startupread.OwnerReader, pin taskdir.RootPin, reference infrastartup.StartupReference, boot string) error {
	evidence, err := Load(ctx, reader, pin, reference)
	if err != nil {
		return err
	}
	if err = ValidateBoot(evidence.Intent, pin, boot); err != nil {
		return err
	}
	if err = tx.Native().ContextFault(ctx); err != nil {
		return err
	}
	var record Record
	if err = tx.ReadSettlement(reference.Sequence, &record); err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, err)
	}
	return evidence.Reobserve(record, boot, tx.Native().ProcessPresent)
}
