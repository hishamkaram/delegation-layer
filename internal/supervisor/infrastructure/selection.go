package infrastructure

import (
	"context"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/launchselection"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
)

// resolveSelectedContext is the request handler's sole default-selection edge.
// The epoch body owns defaultReference; the requester publishes any selected
// immutable context in this target journal before sending its reference. The
// journal remains authoritative and retains those records until root disposal.
// This returns detached launch data, never native authority or readiness.
func resolveSelectedContext(ctx context.Context, journal *intentJournal, defaultReference, requested infralaunch.LaunchContextReference) (infralaunch.LaunchContext, infralaunch.LaunchContextReference, error) {
	if ctx == nil || journal == nil {
		return infralaunch.LaunchContext{}, infralaunch.LaunchContextReference{}, os.ErrInvalid
	}
	reference := launchselection.Reference(defaultReference, requested)
	record, err := journal.readContext(ctx, reference)
	if err != nil {
		return infralaunch.LaunchContext{}, infralaunch.LaunchContextReference{}, err
	}
	if err = launchselection.Validate(record, reference, journal.pin); err != nil {
		return infralaunch.LaunchContext{}, infralaunch.LaunchContextReference{}, err
	}
	return record.Clone(), reference, nil
}
