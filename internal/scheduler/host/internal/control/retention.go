package control

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

// RetentionStatus binds both reads to one authenticated host. Only its
// explicit rejection of the new action permits a legacy observation.
func RetentionStatus(ctx context.Context, epoch journal.Epoch) (hostretention.Status, error) {
	reply, err := Exchange[wire.RetentionV2Response](ctx, epoch, wire.RetentionV2Action)
	if err != nil {
		return hostretention.Status{}, err
	}
	if err = validateRetentionReply(epoch, reply.Status, reply.Accepted, reply.Code, reply.Report != nil); err != nil {
		return hostretention.Status{}, err
	}
	if reply.Code == "invalid_control" {
		return legacyRetention(ctx, epoch)
	}
	return reply.Report.Value()
}

func legacyRetention(ctx context.Context, epoch journal.Epoch) (hostretention.Status, error) {
	reply, err := Exchange[wire.RetentionResponse](ctx, epoch, "retention")
	if err != nil {
		return hostretention.Status{}, err
	}
	if err = validateRetentionReply(epoch, reply.Status, reply.Accepted, reply.Code, reply.Retention != nil); err != nil {
		return hostretention.Status{}, err
	}
	if reply.Code == "invalid_control" {
		return hostretention.Status{State: hostretention.Unsupported}, nil
	}
	return reply.Retention.Value()
}

func validateRetentionReply(epoch journal.Epoch, status wire.Status, accepted bool, code string, hasReport bool) error {
	if err := ValidateResponse(status, epoch); err != nil {
		return err
	}
	if _, err := status.Value(); err != nil || status.State == "" || accepted {
		return hostretention.ErrInvalid
	}
	if code == "" && !hasReport || code != "" && hasReport {
		return hostretention.ErrInvalid
	}
	if code != "" && code != "invalid_control" {
		return ResponseError(code)
	}
	return nil
}
