package recordfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/barrier"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

const StagePrefix = ".private-record-"

func Publish(base, destination string, data []byte) (resultErr error) {
	file, stagePath, err := CreateStage(base, StagePrefix)
	if err != nil {
		return err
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
		return errors.Join(fmt.Errorf("%w: write private record: %w", protocol.ErrConfiguration, writeErr), file.Close())
	}
	if err = barrier.File(file); err != nil {
		return errors.Join(fmt.Errorf("%w: sync private record: %w", protocol.ErrConfiguration, err), file.Close())
	}
	if err = file.Close(); err != nil {
		return fmt.Errorf("%w: close private record: %w", protocol.ErrConfiguration, err)
	}
	if err = os.Link(stagePath, destination); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: publish private record: %w", protocol.ErrConfiguration, err)
		}
		// Every EEXIST loser removes its own stage and barriers the directory,
		// which also repairs a winner whose publisher stopped before its
		// barrier; only then is the winner compared.
		cleanupErr := CommitStage(base, &stagePath, "losing private record stage")
		if errors.Is(cleanupErr, prooferr.ErrUncertainDurability) {
			// An unproven winner is not yet a conflict; the retry proves it.
			return cleanupErr
		}
		existing, readErr := Read(destination, protocol.MaxControlBytes)
		if readErr != nil {
			return prooferr.Classify(protocol.ErrBinding, readErr, cleanupErr)
		}
		if !bytes.Equal(existing, data) {
			return prooferr.Classify(protocol.ErrBinding, cleanupErr)
		}
		return cleanupErr
	}
	return CommitStage(base, &stagePath, "private record stage")
}

// CommitStage unlinks only this attempt's stage, then one directory
// barrier makes the stage removal and any linked destination durable together.
// It completes a linked create-once publication and an EEXIST loser alike. The
// caller's deferred removal is disarmed first, so the stage is never unlinked
// twice; the barrier is attempted even when the unlink fails. A failed barrier
// leaves the linked record visible but unproven, so it is reported as
// uncertain durability with its cause.
func CommitStage(base string, stagePath *string, stageContext string) error {
	stage := *stagePath
	*stagePath = ""
	var removeErr error
	if err := os.Remove(stage); err != nil {
		removeErr = fmt.Errorf("%w: remove %s: %w", protocol.ErrConfiguration, stageContext, err)
	}
	return errors.Join(Acknowledge(base), removeErr)
}

// Acknowledge makes every record already read from base
// durable. A record is visible from its link or rename but durable only after
// this directory barrier, so a caller that grants authority from a visible
// record (a daemon stop or start, a journal unlink, a reported fence, an
// answer another package commits on) acknowledges once after its reads and
// before that effect. Passive observers never call it, and it proves nothing
// about a record that was absent.
func Acknowledge(base string) error {
	if err := SyncDirectory(base); err != nil {
		return errors.Join(prooferr.ErrUncertainDurability, err)
	}
	return nil
}
