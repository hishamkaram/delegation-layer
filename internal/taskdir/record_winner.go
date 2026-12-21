package taskdir

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stageoutcome"
)

// recordSame always validates an existing record before comparing it. It bounds
// a new serialization only after existing-first retry comparison.
func (td *TaskDir) recordSame(name string, record any, readSame func() (bool, error)) error {
	same, err := readSame()
	if err == nil {
		return td.acknowledgeSame(name, same)
	}
	if !task.RecordAbsent(err) {
		return td.winnerReadError(name, err)
	}
	data, err := recordcodec.MarshalControl(record)
	if err != nil {
		return err
	}
	_, cleanup, err := td.store.stageAndCommit(filepath.Dir(filepath.Join(td.Dir, name)), filepath.Base(name), data, td.store.faultInjector)
	if stageoutcome.Winner(err, cleanup) {
		same, readErr := readSame()
		if readErr != nil {
			return prooferr.JoinOutcome(td.winnerReadError(name, readErr), cleanup)
		}
		return prooferr.JoinOutcome(td.acknowledgeSame(name, same), cleanup)
	}
	return errors.Join(err, cleanup)
}

// winnerReadError returns the failure of reading or judging an existing
// winner. A winner whose content failed, or that decoded but failed its
// semantic check, is a verdict on that winner, so the winner is proven first
// and a failed proof is returned with only the independent I/O fault beside
// it. A winner whose bytes could not be read decided nothing: its I/O
// failure needs no proof and is returned unchanged, as are a failed proof
// and an interruption.
func (td *TaskDir) winnerReadError(name string, readErr error) error {
	if errors.Is(readErr, prooferr.ErrUncertainDurability) || prooferr.ContextInterruptionOnly(readErr) {
		return readErr
	}
	// A no-follow open refuses a symlink before reading any winner bytes.
	// It decides no comparison and is not an independent native fault.
	// A close fault beside an unsafe or absent winner is independent. The
	// close cannot exempt the accompanying finding from its proof.
	onlyIO := recordfault.IOFailed(readErr) && prooferr.AllErrorCauses(readErr, recordfault.Native)
	if (onlyIO || errors.Is(readErr, syscall.ELOOP)) && !recordfault.ContentFailed(readErr) {
		return readErr
	}
	if err := td.acknowledgeRecord(name); err != nil {
		if failure := recordfault.IOFaults(readErr); failure != nil {
			return errors.Join(err, failure)
		}
		return err
	}
	return readErr
}

// acknowledgeSame proves a validated winner durable before comparing it with
// this candidate: a failed earlier publication can leave it visible without
// its directory barrier, and an unproven winner is neither a match nor a
// mismatch.
func (td *TaskDir) acknowledgeSame(name string, same bool) error {
	if err := td.acknowledgeRecord(name); err != nil {
		return err
	}
	if !same {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// recordSameContext is the cancellation-aware counterpart to recordSame. It
// checks the context before reading or staging, then delegates staging to the
// durable context path. Once staging starts, stageReaderContext retains
// ownership of barriers and cleanup even when cancellation is observed.
func (td *TaskDir) recordSameContext(ctx context.Context, name string, record any, readSame func() (bool, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	same, err := readSame()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return prooferr.JoinOutcome(ctxErr, recordfault.IOFaults(err))
	}
	if err == nil {
		return td.acknowledgeSameContext(ctx, name, same)
	}
	if !task.RecordAbsent(err) {
		return td.winnerReadError(name, err)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	data, err := recordcodec.MarshalControl(record)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	dirPath := filepath.Dir(filepath.Join(td.Dir, name))
	filename := filepath.Base(name)
	_, cleanup, commitErr := td.store.stageReaderContext(ctx, dirPath, filename, bytes.NewReader(data), td.store.faultInjector)
	if stageoutcome.Winner(commitErr, cleanup) {
		return td.reconcileStagedWinnerContext(ctx, name, cleanup, readSame)
	}
	return errors.Join(commitErr, cleanup)
}

func (td *TaskDir) acknowledgeSameContext(ctx context.Context, name string, same bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return td.acknowledgeSame(name, same)
}

func (td *TaskDir) reconcileStagedWinnerContext(ctx context.Context, name string, cleanup error, readSame func() (bool, error)) error {
	if err := ctx.Err(); err != nil {
		return errors.Join(cleanup, err)
	}
	same, readErr := readSame()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return prooferr.JoinOutcome(cleanup, ctxErr, recordfault.IOFaults(readErr))
	}
	if readErr != nil {
		return prooferr.JoinOutcome(td.winnerReadError(name, readErr), cleanup)
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(cleanup, err)
	}
	return prooferr.JoinOutcome(td.acknowledgeSame(name, same), cleanup)
}
