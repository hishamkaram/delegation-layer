package configrecord

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/barrier"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func StageMigration(base string, data []byte) (path string, cleanup func() error, resultErr error) {
	file, path, err := recordfile.CreateStage(base, ".migration-pueue-")
	if err != nil {
		return "", nil, err
	}
	cleanup = func() error {
		return errors.Join(os.Remove(path), recordfile.SyncDirectory(base))
	}
	written, writeErr := file.Write(data)
	if writeErr != nil || written != len(data) {
		if writeErr == nil {
			writeErr = io.ErrShortWrite
		}
		return "", nil, errors.Join(fmt.Errorf("%w: write migration supervisor config: %w", protocol.ErrConfiguration, writeErr), file.Close(), cleanup())
	}
	if err = barrier.File(file); err != nil {
		return "", nil, errors.Join(fmt.Errorf("%w: sync migration supervisor config: %w", protocol.ErrConfiguration, err), file.Close(), cleanup())
	}
	if err = file.Close(); err != nil {
		return "", nil, errors.Join(fmt.Errorf("%w: close migration supervisor config: %w", protocol.ErrConfiguration, err), cleanup())
	}
	if err = recordfile.SyncDirectory(base); err != nil {
		return "", nil, errors.Join(err, cleanup())
	}
	return path, cleanup, nil
}
