package provision

import (
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func EnsureRuntime(configPath, base string, resolution pathcontext.Context) error {
	resolved, err := configrecord.Read(configPath, base, resolution)
	if err != nil {
		return err
	}
	for _, directory := range []string{resolved.PueueDirectory, resolved.RuntimeDirectory} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return fmt.Errorf("%w: create private supervisor data: %w", protocol.ErrConfiguration, err)
		}
		if err := privatepath.RejectSymlinks(directory); err != nil {
			return err
		}
	}
	return nil
}
