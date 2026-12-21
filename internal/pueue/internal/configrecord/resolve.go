package configrecord

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
)

// Resolve parses the observed bytes before consulting the caller's path context.
// Callers authenticating a binding also need the context used to resolve it.
func Resolve(data []byte, resolve func() (pathcontext.Context, error)) (configpath.Resolved, pathcontext.Context, error) {
	config, err := protocolconfig.ParseConfig(data)
	if err != nil {
		return configpath.Resolved{}, pathcontext.Context{}, err
	}
	resolution, err := resolve()
	if err != nil {
		return configpath.Resolved{}, pathcontext.Context{}, err
	}
	resolved, err := configpath.Resolve(config, resolution)
	if err != nil {
		return configpath.Resolved{}, pathcontext.Context{}, err
	}
	return resolved, resolution, nil
}
