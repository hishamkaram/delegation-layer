package pueue

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// PrivateBootstrapPending reports bootstrap intent or an unfinished lifecycle
// fence. Pending alone never grants startup or configuration repair authority.
func PrivateBootstrapPending(stateRoot string) (bool, error) {
	record, found, err := bootstraprecord.Read(stateRoot)
	return found && (record.RuntimeRestart == nil || bootstraprecord.RuntimePending(record)), err
}

// Called only inside an existing generation commit callback. A later genuine
// bootstrap may supersede a completed receipt, with actual EX retained; an
// unfinished runtime transition is never replaced by generic bootstrap.
func markPrivateBootstrapPendingWithinCommit(ctx context.Context, stateRoot string) error {
	record, _, err := bootstraprecord.Read(stateRoot)
	if err != nil {
		return err
	}
	if record.DrainV1 != nil {
		return upgradestate.ErrPrivateUpgradePending
	}
	if record.RuntimeRestart == nil {
		return markPrivateBootstrapPending(stateRoot)
	}
	if bootstraprecord.RuntimePending(record) {
		return restartstate.ErrPrivateRuntimeRestartPending
	}
	if err = requireRuntimeRestartBootstrapEX(ctx, stateRoot); err != nil {
		return err
	}
	data, err := controlrecord.MarshalCanonical(bootstraprecord.Record{SchemaVersion: task.SchemaVersion})
	if err != nil {
		return err
	}
	return recordfile.Replace(filepath.Join(stateRoot, privatepath.SupervisorDirectory), bootstraprecord.Path(stateRoot),
		".private-bootstrap-", "private bootstrap journal", data, true)
}

func markPrivateBootstrapPending(stateRoot string) error {
	data, err := controlrecord.MarshalCanonical(bootstraprecord.Record{SchemaVersion: task.SchemaVersion})
	if err != nil {
		return fmt.Errorf("%w: marshal private bootstrap journal: %w", protocol.ErrConfiguration, err)
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	return recordfile.Publish(base, bootstraprecord.Path(stateRoot), data)
}

func clearPrivateBootstrapPending(stateRoot string) error {
	record, found, err := bootstraprecord.Read(stateRoot)
	if err != nil || !found {
		return err
	}
	// Generic clear preserves runtime receipts and upgrade fences. Each
	// lifecycle owner alone settles its exact record.
	if record.RuntimeRestart != nil || record.DrainV1 != nil {
		return nil
	}
	if err = os.Remove(bootstraprecord.Path(stateRoot)); err != nil && !prooferr.DecisionIs(err, os.ErrNotExist) {
		return fmt.Errorf("%w: remove private bootstrap journal: %w", protocol.ErrConfiguration, err)
	}
	return recordfile.SyncDirectory(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
}
