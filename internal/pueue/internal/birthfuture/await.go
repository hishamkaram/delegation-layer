package birthfuture

import (
	"context"
	"errors"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

// Await consumes neither the Wait nor the start owner's stored identity.
// Publication can be interrupted without losing the accepted start.
func Await(ctx context.Context, ready <-chan struct{}, get func() (processidentity.ProcessRef, bool, error)) (processidentity.ProcessRef, error) {
	if ready == nil || get == nil {
		return processidentity.ProcessRef{}, protocol.ErrUnknown
	}
	select {
	case <-ready:
	case <-ctx.Done():
		return processidentity.ProcessRef{}, ctx.Err()
	}
	birth, known, err := get()
	if err != nil || !known {
		return processidentity.ProcessRef{}, errors.Join(protocol.ErrUnknown, err)
	}
	return birth, nil
}
