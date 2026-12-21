package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootbinding"

	"golang.org/x/sys/unix"
)

// RootContextReplacementInjector exercises the actual rooted replacement and
// readback boundary. It supplies faults, never a replacement storage owner.
type RootContextReplacementInjector interface {
	OnBeforeRootContextRename(stage, destination string) error
	OnAfterRootContextRename(destination string) error
	OnRootContextBarrier(path string) error
}

func (s *Store) replaceRootContextRecord(ctx context.Context, expectedToken string, old rootContextSnapshot, candidate []byte) error {
	id, err := randomid.NewRandomID()
	if err != nil {
		return err
	}
	name := "root-context." + id + ".tmp"
	created, err := s.stageRootContextCandidate(ctx, name, candidate)
	if !created && prooferr.ContextInterruptionOnly(err) {
		// This attempt staged nothing, so it cannot have replaced root.json.
		return err
	}
	if err != nil {
		readbackErr := s.classifyRootContextReplacement(context.WithoutCancel(ctx), old, candidate, err)
		if !created {
			return readbackErr
		}
		return prooferr.JoinOutcome(readbackErr, s.removeRootContextCandidate(name))
	}
	// Recheck the exact observed root and history before rename. Our published
	// candidate is intentionally excluded from this check's stage classification.
	if err = s.revalidateRootContextReplacement(ctx, expectedToken, old, name); err != nil {
		return prooferr.JoinOutcome(err, s.removeRootContextCandidate(name))
	}
	err = s.renameRootContextRecord(name)
	readbackErr := s.classifyRootContextReplacement(context.WithoutCancel(ctx), old, candidate, err)
	// Remove only this invocation's known stage. A missing name after rename
	// is expected; the authoritative root winner is never unlinked.
	return prooferr.JoinOutcome(readbackErr, s.removeRootContextCandidate(name))
}

// Reuse the rooted canonical stage writer and file barrier, then replace in one
// rename. The exact stage name remains owned across every ambiguous failure.
func (s *Store) stageRootContextCandidate(ctx context.Context, name string, data []byte) (bool, error) {
	destination := filepath.Join(s.Root, "root.json")
	file, err := s.openStageContext(ctx, filepath.Join(s.Root, name), destination, s.faultInjector)
	if err != nil {
		return false, err
	}
	if err = stagefile.WriteReader(file, bytes.NewReader(data), destination, s.faultInjector); err != nil {
		return true, errors.Join(err, file.Close())
	}
	return true, stagefile.BarrierAndClose(file, destination, s.faultInjector)
}

func (s *Store) revalidateRootContextReplacement(ctx context.Context, expectedToken string, old rootContextSnapshot, ownedStage string) error {
	pin, err := s.PinRootContext(ctx)
	if err != nil {
		return err
	}
	_, data, err := s.readRootContextRecord(ctx)
	if err != nil {
		return err
	}
	if !pin.Equal(old.pin) || !bytes.Equal(data, old.data) {
		return task.ErrRequestConflict
	}
	if err = s.refuseRootContextStagesExcept(ctx, s.Root, ownedStage); err != nil {
		return err
	}
	history, err := s.rootContextHistory(ctx, expectedToken)
	if err != nil {
		return err
	}
	if err = s.proveRootContextInputs(ctx, history.entries, false); err != nil {
		return err
	}
	if history.digest != old.result.HistorySHA256 {
		return task.ErrRequestConflict
	}
	return ctx.Err()
}

func (s *Store) renameRootContextRecord(name string) (resultErr error) {
	destination := filepath.Join(s.Root, "root.json")
	hooks, hooked := s.faultInjector.(RootContextReplacementInjector)
	if hooked {
		if err := hooks.OnBeforeRootContextRename(filepath.Join(s.Root, name), destination); err != nil {
			return err
		}
	}
	parent, err := s.openDir(s.Root)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, parent.Close()) }()
	if err = unix.Renameat(int(parent.Fd()), name, int(parent.Fd()), "root.json"); err != nil {
		return err
	}
	if hooked {
		return hooks.OnAfterRootContextRename(destination)
	}
	return nil
}

// Replacement readback has four outcomes: exact old, exact candidate, a
// conflicting winner, or absent/unreadable. Absence never initializes a root.
func (s *Store) classifyRootContextReplacement(ctx context.Context, old rootContextSnapshot, candidate []byte, cause error) error {
	winner, err := s.readBytesContext(ctx, filepath.Join(s.Root, "root.json"), controlrecord.MaxControlRecordSize)
	if err = rootbinding.RequireCandidate(winner, old.data, candidate, err, cause); err != nil {
		return err
	}
	pin, pinErr := s.PinRootContext(ctx)
	if pinErr != nil {
		return prooferr.JoinOutcome(cause, pinErr)
	}
	if !pin.Equal(old.pin) {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, cause)
	}
	if err = s.barrierRootContextRecord(candidate, "root replacement durability"); err != nil {
		return prooferr.JoinOutcome(err, cause)
	}
	return nil
}

// barrierRootContextRecord makes the root context record durable after
// rereading it, and owns the classification of the result: a record that no
// longer holds the expected bytes is an invariant fault, and any failure to
// reach, read or sync it is uncertain durability under scope.
func (s *Store) barrierRootContextRecord(expected []byte, scope string) error {
	matched, err := s.syncRootContextRecord(expected)
	if err != nil {
		return recordfault.Barrier(scope, err)
	}
	if !matched {
		return fmt.Errorf("%w: root context record changed before its barrier", task.ErrInvariantFault)
	}
	return nil
}

// syncRootContextRecord rereads the root context record and, when it still
// holds the expected bytes, syncs it and the root directory.
func (s *Store) syncRootContextRecord(expected []byte) (matched bool, resultErr error) {
	path := filepath.Join(s.Root, "root.json")
	if hooks, ok := s.faultInjector.(RootContextReplacementInjector); ok {
		if err := hooks.OnRootContextBarrier(path); err != nil {
			return false, err
		}
	}
	file, err := s.openFile(path, os.O_RDONLY)
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	data, err := boundedio.ReadControlRecord(file)
	if err != nil {
		return false, err
	}
	if !bytes.Equal(data, expected) {
		return false, nil
	}
	return true, errors.Join(diskbarrier.BarrierFile(file), s.barrierDir(s.Root))
}

func (s *Store) removeRootContextCandidate(name string) error {
	path := filepath.Join(s.Root, name)
	file, err := s.openFile(path, os.O_RDONLY)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return s.cleanupStage(path, filepath.Join(s.Root, "root.json"), s.faultInjector)
}
