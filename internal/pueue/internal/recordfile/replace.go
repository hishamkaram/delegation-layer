package recordfile

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/barrier"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Replace stages one existing private record and atomically
// replaces it. The caller supplies the stage prefix and record context so the
// error identifies the record being changed. Binding publication requests a
// directory barrier before rename as well as the common barrier afterward.
func Replace(base, destination, stagePrefix, recordContext string, data []byte, syncBeforeRename bool) (resultErr error) {
	file, stagePath, err := CreateStage(base, stagePrefix)
	if err != nil {
		return fmt.Errorf("%w: stage %s replacement: %w", protocol.ErrConfiguration, recordContext, err)
	}
	defer func() {
		if stagePath != "" {
			resultErr = errors.Join(resultErr, os.Remove(stagePath))
		}
	}()
	written, writeErr := file.Write(data)
	if writeErr != nil || written != len(data) {
		if writeErr == nil {
			writeErr = io.ErrShortWrite
		}
		return errors.Join(fmt.Errorf("%w: write %s: %w", protocol.ErrConfiguration, recordContext, writeErr), file.Close())
	}
	if err = barrier.File(file); err != nil {
		return errors.Join(fmt.Errorf("%w: sync %s: %w", protocol.ErrConfiguration, recordContext, err), file.Close())
	}
	if err = file.Close(); err != nil {
		return fmt.Errorf("%w: close %s: %w", protocol.ErrConfiguration, recordContext, err)
	}
	if syncBeforeRename {
		if err = SyncDirectory(base); err != nil {
			return fmt.Errorf("%w: sync %s directory before replacement: %w", protocol.ErrConfiguration, recordContext, err)
		}
	}
	if err = os.Rename(stagePath, destination); err != nil {
		return fmt.Errorf("%w: atomically replace %s: %w", protocol.ErrConfiguration, recordContext, err)
	}
	stagePath = ""
	// The rename is visible from here, so a failed barrier leaves the
	// replacement published but unproven rather than merely misconfigured.
	if err = SyncDirectory(base); err != nil {
		return errors.Join(prooferr.ErrUncertainDurability, fmt.Errorf("%w: sync %s directory after replacement: %w", protocol.ErrConfiguration, recordContext, err))
	}
	return nil
}
