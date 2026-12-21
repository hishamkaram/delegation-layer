package recordfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/barrier"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
)

func CreateStage(base, prefix string) (*os.File, string, error) {
	for range 4 {
		id, err := randomid.NewRandomID()
		if err != nil {
			return nil, "", fmt.Errorf("%w: create staged private supervisor config: %w", protocol.ErrConfiguration, err)
		}
		stagePath := filepath.Join(base, prefix+id)
		file, err := os.OpenFile(stagePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return nil, "", fmt.Errorf("%w: create staged private supervisor config: %w", protocol.ErrConfiguration, err)
		}
		return file, stagePath, nil
	}
	return nil, "", fmt.Errorf("%w: create unique staged private supervisor config: %w", protocol.ErrConfiguration, os.ErrExist)
}

func SyncDirectory(path string) error {
	if err := barrier.Dir(path); err != nil {
		return fmt.Errorf("%w: sync private supervisor directory: %w", protocol.ErrConfiguration, err)
	}
	return nil
}
