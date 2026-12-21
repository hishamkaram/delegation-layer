package upgradebirth

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
)

// Observe reads custody from the resident's actual daemon Wait owner.
type Observe func(context.Context, string, processidentity.ProcessRef) (owned, closed bool, err error)

func Predecessor(ctx context.Context, root string, receipt drainrecord.PredecessorStart, observe Observe) (processidentity.ProcessRef, error) {
	if receipt.PID == 0 {
		return processidentity.ProcessRef{}, upgradestate.Pending("predecessor_birth_unknown", protocol.ErrUnknown)
	}
	boot, err := bootid.Current()
	if err != nil {
		return processidentity.ProcessRef{}, err
	}
	switch bootid.Compare(receipt.BootID, boot) {
	case bootid.Different:
		return processidentity.ProcessRef{}, upgradestate.Pending("predecessor_boot_changed", nil)
	case bootid.Unknown:
		return processidentity.ProcessRef{}, upgradestate.Pending("predecessor_boot_unknown", protocol.ErrUnknown)
	case bootid.Same:
	}
	birth, err := processidentity.NewProcessRef(receipt.PID, receipt.ProcessStart)
	if err != nil {
		return processidentity.ProcessRef{}, err
	}
	if err = checkWait(ctx, root, birth, observe, "predecessor_wait_closed"); err != nil {
		return processidentity.ProcessRef{}, err
	}
	present, err := processwatch.ProcessPresent(birth)
	if err != nil || !present {
		return processidentity.ProcessRef{}, upgradestate.Pending("predecessor_not_ready", errors.Join(protocol.ErrUnknown, err))
	}
	return birth, nil
}

func Successor(ctx context.Context, root string, record migration.Record, observe Observe) (processidentity.ProcessRef, error) {
	u := record.UpgradeGeneration
	if !record.LegacyStopped || !u.AcceptedStart || u.SuccessorBootID == "" {
		return processidentity.ProcessRef{}, protocol.ErrBinding
	}
	boot, err := bootid.Current()
	if err != nil {
		return processidentity.ProcessRef{}, err
	}
	if bootid.Compare(u.SuccessorBootID, boot) != bootid.Same {
		return processidentity.ProcessRef{}, upgradestate.Pending("successor_boot_changed", nil)
	}
	birth, err := processidentity.NewProcessRef(u.SuccessorPID, u.SuccessorProcessStart)
	if err != nil {
		return processidentity.ProcessRef{}, err
	}
	if err = checkWait(ctx, root, birth, observe, "successor_wait_closed"); err != nil {
		return processidentity.ProcessRef{}, err
	}
	return birth, nil
}

func checkWait(ctx context.Context, root string, birth processidentity.ProcessRef, observe Observe, closedReason string) error {
	owned, closed, err := observe(ctx, root, birth)
	if err != nil {
		return err
	}
	if !owned && closed {
		return protocol.ErrBinding
	}
	if closed {
		return upgradestate.Pending(closedReason, nil)
	}
	return nil
}
