package drainread

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Subject(root taskdir.RootPin) migration.UpgradeRoot {
	return migration.UpgradeRoot{Path: root.Root(), ID: root.RootID(), Device: root.UpgradeDevice(), Inode: root.Inode()}
}

func Read(root taskdir.RootPin, op upgradestate.UpgradeOperationID) (drainrecord.Record, bool, error) {
	bootstrap, found, err := bootstraprecord.Read(root.Root())
	if err != nil || !found || bootstrap.DrainV1 == nil {
		return drainrecord.Record{}, false, err
	}
	record := *bootstrap.DrainV1
	if record.Root != Subject(root) {
		return drainrecord.Record{}, false, taskfault.ErrIdentityMismatch
	}
	if op != "" && record.OperationID != op {
		return drainrecord.Record{}, false, upgradestate.ErrPrivateUpgradeOperation
	}
	return record, true, nil
}
