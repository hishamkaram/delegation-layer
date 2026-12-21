package stoprpc

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/peerauth"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/stoprecord"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func ReobserveLatest(ctx context.Context, reader *taskdir.ReadOnlyStore, selected stoprecord.Locator) (stoprecord.Locator, error) {
	current, found, err := stoprecord.ReadLatest(ctx, reader)
	if err != nil {
		return current, err
	}
	if !found {
		return current, infraorigin.ErrIdentity
	}
	return matchSelectedOwnerStopLocator(ctx, current, selected)
}

func ReobserveSelected(ctx context.Context, reader *taskdir.ReadOnlyStore, selected stoprecord.Locator) (stoprecord.Locator, error) {
	current, err := stoprecord.ReadSequence(ctx, reader, selected.Pin, selected.Reference.Sequence)
	if err != nil {
		return current, err
	}
	return matchSelectedOwnerStopLocator(ctx, current, selected)
}

func matchSelectedOwnerStopLocator(ctx context.Context, current, selected stoprecord.Locator) (stoprecord.Locator, error) {
	if current.Pin != selected.Pin || current.Reference != selected.Reference || current.Assumption != selected.Assumption || current.Publication != selected.Publication || current.PublicationSHA256 != selected.PublicationSHA256 || current.BootID != selected.BootID || (selected.ServingReleased && !current.ServingReleased) || (selected.SettledAbsent && !current.SettledAbsent) {
		return current, infraorigin.ErrIdentity
	}
	return current, peerauth.RequireBoot(ctx, current.BootID)
}

func ProcessPresent(ctx context.Context, selected stoprecord.Locator) (bool, error) {
	if err := peerauth.RequireBoot(ctx, selected.BootID); err != nil {
		return false, err
	}
	reference, err := selected.Assumption.Process.Reference()
	if err != nil {
		return false, err
	}
	present, err := processwatch.ProcessPresent(reference)
	return present, errors.Join(err, ctx.Err())
}
