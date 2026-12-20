package taskdir

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

// Publication retains the exact candidate through bounded absent/matching/
// conflicting/unreadable readback. A prior write error never establishes absence.
func (s *Store) commitConnectorRecordContext(ctx context.Context, directory, name string, data []byte) error {
	var writeErr, cleanupErr error
	for attempt := 0; attempt < 2; attempt++ {
		_, cleanupErr, writeErr = s.stageReaderOwnedContext(ctx, directory, name, bytes.NewReader(data), s.faultInjector)
		winner, readErr := s.readBytesContext(ctx, filepath.Join(directory, name), controlrecord.MaxControlRecordSize)
		if task.RecordAbsent(readErr) && attempt == 0 {
			continue
		}
		if readErr != nil {
			return prooferr.JoinOutcome(writeErr, cleanupErr, prooferr.RecordObservation(readErr))
		}
		// The read winner is proven before either verdict: a failed proof is
		// uncertain durability, never a match or a conflict.
		if err := s.acknowledgeDirectory(directory); err != nil {
			return prooferr.JoinOutcome(writeErr, cleanupErr, err)
		}
		if !bytes.Equal(winner, data) {
			return prooferr.Classify(task.ErrInvariantFault, writeErr, cleanupErr)
		}
		return cleanupErr
	}
	return prooferr.JoinOutcome(writeErr, cleanupErr, prooferr.ErrUncertainDurability)
}

// ConnectorVerificationInjector extends per-store fault injection at the real
// existing-evidence persistence barrier. It changes no production policy.
type ConnectorVerificationInjector interface{ OnConnectorVerificationBarrier(path string) error }

func (s *Store) connectorVerificationHook(path string) error {
	if injector, ok := s.faultInjector.(ConnectorVerificationInjector); ok {
		return injector.OnConnectorVerificationBarrier(path)
	}
	return nil
}

// barrierConnectorEvidence issues one barrier of existing evidence. A cancelled caller
// keeps its own error; every failure of the barrier itself is
// prooferr.ErrUncertainDurability, so no closure is proven and a retry repeats it.
func (s *Store) barrierConnectorEvidence(ctx context.Context, path string, barrier func() error) error {
	var hookErr error
	if err := s.connectorVerificationHook(path); err != nil {
		hookErr = recordfault.Barrier("", err)
	}
	if err := errors.Join(hookErr, ctx.Err()); err != nil {
		return err
	}
	if err := barrier(); err != nil {
		return recordfault.Barrier("", err)
	}
	return nil
}
