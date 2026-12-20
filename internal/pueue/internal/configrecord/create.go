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

func Create(configPath, base, data string) (resultErr error) {
	file, stagePath, err := recordfile.CreateStage(base, ".pueue.yml-")
	if err != nil {
		return err
	}
	defer func() {
		if stagePath != "" {
			resultErr = errors.Join(resultErr, os.Remove(stagePath))
		}
	}()

	written, writeErr := file.WriteString(data)
	if writeErr != nil || written != len(data) {
		if writeErr == nil {
			writeErr = io.ErrShortWrite
		}
		return errors.Join(
			fmt.Errorf("%w: write staged private supervisor config: %w", protocol.ErrConfiguration, writeErr),
			file.Close(),
		)
	}
	if err = barrier.File(file); err != nil {
		return errors.Join(
			fmt.Errorf("%w: sync staged private supervisor config: %w", protocol.ErrConfiguration, err),
			file.Close(),
		)
	}
	if err = file.Close(); err != nil {
		return fmt.Errorf("%w: close staged private supervisor config: %w", protocol.ErrConfiguration, err)
	}

	if err = os.Link(stagePath, configPath); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: publish private supervisor config: %w", protocol.ErrConfiguration, err)
		}
		// The loser's barrier also repairs the winner's durability, so it is
		// attempted even when the stage removal fails.
		if removeErr := os.Remove(stagePath); removeErr != nil {
			return errors.Join(
				fmt.Errorf("%w: discard competing private supervisor config: %w", protocol.ErrConfiguration, removeErr),
				err,
				recordfile.Acknowledge(base),
			)
		}
		stagePath = ""
		return recordfile.Acknowledge(base)
	}
	return recordfile.CommitStage(base, &stagePath, "staged private supervisor config")
}
