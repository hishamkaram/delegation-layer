package restartview

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
)

// Observe only reads the exact retained reference. Missing
// proof is not proof of an earlier failure/success and never authorizes retry.
func Observe(ctx context.Context, root string, from restartstate.RuntimeRestartReference) (restartstate.PrivateRuntimeRestartObservation, error) {
	if err := runtimeRestartReadContext(ctx); err != nil {
		return restartstate.PrivateRuntimeRestartObservation{}, err
	}
	if err := restartstate.ValidateReference(from); err != nil {
		return restartstate.PrivateRuntimeRestartObservation{}, err
	}
	bootstrap, found, err := bootstraprecord.Read(root)
	if err != nil {
		return restartstate.PrivateRuntimeRestartObservation{}, err
	}
	if err = ctx.Err(); err != nil {
		return restartstate.PrivateRuntimeRestartObservation{}, err
	}
	if !found || bootstrap.RuntimeRestart == nil || bootstrap.RuntimeRestart.From != from {
		return restartstate.PrivateRuntimeRestartObservation{}, restartstate.ReferenceNotRetained()
	}
	return bootstrap.RuntimeRestart.Observation(), nil
}

func runtimeRestartReadContext(ctx context.Context) error {
	if ctx == nil {
		return context.Canceled
	}
	return ctx.Err()
}

// Pending derives the runtime-purpose admission fence.
// Unlike ordinary bootstrap, it never grants initial configuration repair.
func Pending(ctx context.Context, root string) (bool, error) {
	if err := runtimeRestartReadContext(ctx); err != nil {
		return false, err
	}
	record, _, err := bootstraprecord.Read(root)
	if err != nil {
		return false, err
	}
	if err = ctx.Err(); err != nil {
		return false, err
	}
	return bootstraprecord.RuntimePending(record), nil
}

// PairPending reports exact restart ownership independently of
// executable availability. Losing a target file never grants a new generation.
func PairPending(root string) (bool, error) {
	record, found, err := bootstraprecord.Read(root)
	return found && record.Restart != nil, err
}
