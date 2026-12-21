package process

import (
	"context"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
)

func Identity(ref processidentity.ProcessRef) protocol.Identity {
	return protocol.Identity{PID: ref.PID(), StartToken: ref.StartToken()}
}

func Present(value protocol.Identity) (bool, error) {
	ref, err := processidentity.NewProcessRef(value.PID, value.StartToken)
	if err != nil {
		return false, err
	}
	return processwatch.ProcessPresent(ref)
}

func WaitAbsent(ctx context.Context, value protocol.Identity) error {
	ref, err := processidentity.NewProcessRef(value.PID, value.StartToken)
	if err != nil {
		return err
	}
	return processwatch.WaitProcessAbsent(ctx, ref)
}
