package journal

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pathstate"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
)

// ForegroundFinished accepts only a receipt from this exact foreground host.
// It is a passive observation and never proves durability for a stop request.
func ForegroundFinished(ctx context.Context, reader recordSource, epoch Epoch) (bool, error) {
	data, err := reader.ReadSchedulerHostRecordContext(ctx, ForegroundDoneName(epoch.Sequence))
	if pathstate.OnlyMissing(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var record ForegroundDone
	if err = controlrecord.DecodeStrict(data, &record); err != nil {
		return false, err
	}
	if record.RootID != epoch.RootID || record.Epoch != epoch.Epoch || record.Host != epoch.Host {
		return false, protocol.ErrIdentity
	}
	return true, nil
}
