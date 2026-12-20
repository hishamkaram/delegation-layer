package migrationjournal

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Atomic replacement may commit before its directory barrier reports a fault.
// The same store, EX and guard identify the canonical winner before returning.
func SettleWrite(base string, before, after migration.Record, writeErr error) error {
	winner, found, readErr := Read(base)
	if readErr != nil {
		return errors.Join(writeErr, readErr)
	}
	if found && winner == after {
		return writeErr
	}
	if writeErr != nil && (found && winner == before || !found && before == (migration.Record{})) {
		return writeErr
	}
	return prooferr.Classify(protocol.ErrBinding, writeErr)
}
