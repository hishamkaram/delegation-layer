package migrationhistory

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Latest(root string) (migration.Record, error) {
	history, found, err := Read(filepath.Join(root, privatepath.SupervisorDirectory))
	if err != nil || !found || len(history.Migrations) == 0 {
		return migration.Record{}, prooferr.Classify(protocol.ErrBinding, err)
	}
	// The canonical writer appends completed transitions, including same-target
	// births. The final immutable record is the current completed native edge.
	return history.Migrations[len(history.Migrations)-1], nil
}
