package configrecord

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Read(configPath, base string, resolution pathcontext.Context) (configpath.Resolved, error) {
	data, err := recordfile.Read(configPath, protocol.MaxControlBytes)
	if err != nil {
		return configpath.Resolved{}, fmt.Errorf("%w: read private supervisor config: %w", protocol.ErrConfiguration, err)
	}
	return configpath.Private(data, base, resolution)
}
