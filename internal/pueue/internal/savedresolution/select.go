package savedresolution

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Select returns the saved resolution and matching command environment when
// present. A nil resolution preserves the caller's existing options.
func Select(saved supervisorref.SupervisorRef, requested *pathcontext.Context, environment []string) (*pathcontext.Context, []string, error) {
	resolution, present, err := pathcontext.FromBinding(saved)
	if err != nil {
		return nil, nil, prooferr.Classify(protocol.ErrBinding, err)
	}
	if !present {
		return nil, environment, nil
	}
	if requested != nil && !pathcontext.Same(*requested, resolution) {
		return nil, nil, protocol.ErrConfiguration
	}
	if environment == nil || len(environment) > 0 {
		environment = controlenv.ForResolution(environment, resolution)
	}
	return &resolution, environment, nil
}

func Private(resolution *pathcontext.Context, pinned bool, environment []string) (pathcontext.Context, error) {
	if pinned && resolution != nil {
		return *resolution, nil
	}
	return pathcontext.ResolvePrivate(controlenv.ForCommand(environment), resolution)
}
