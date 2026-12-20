package commandstatus

import (
	"context"
	"errors"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandclass"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// ErrStatusOperational identifies a completed status command that could not
// produce a valid queue snapshot. ErrUnknown may still be joined for callers
// that treat every non-match as uncertainty, but this sentinel distinguishes
// malformed output, schema failures, and nonzero exits from a valid no-match.
var ErrStatusOperational = errors.New("pueue status observation failed")

// ErrStatusTransient marks a completed status command that failed before it
// produced a usable snapshot for a reason that may clear on a later bounded
// observation. Parser, schema, identity, binding, and output-limit failures do
// not carry this sentinel.
var ErrStatusTransient = errors.New("pueue status observation temporarily unavailable")

var ErrStatusControlLimit = errors.New("pueue supervisor status output limit exceeded")

func ObservationError(err error) error {
	if err == nil || transport.PendingFrom(err) != nil {
		return err
	}
	classified := errors.Join(ErrStatusOperational, err)
	if transientStatusCommandError(err) {
		classified = errors.Join(classified, ErrStatusTransient)
	}
	return classified
}

func transientStatusCommandError(err error) bool {
	if err == nil || errors.Is(err, protocol.ErrControlLimit) {
		return false
	}
	return commandclass.CompletedExit(err) || errors.Is(err, syscall.EAGAIN) ||
		errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.ENOMEM)
}

// statusCommandError attributes one status command's observation error. A
// command that never started is no observation: when the caller's own ended
// context is its only cause, that interruption is returned unchanged, as the
// in-process path does. A started command, a live caller, a pending handle or
// any independent preparation or cleanup fault keeps status attribution.
func CommandError(ctx context.Context, result transport.CommandResult, err error) error {
	if !result.Started && commandclass.CallerInterrupted(ctx, err) {
		return err
	}
	return ObservationError(err)
}

func ClassifyReady(result transport.CommandResult, err error) (transport.CommandResult, error) {
	if errors.Is(err, protocol.ErrControlLimit) {
		return result, errors.Join(err, ErrStatusControlLimit)
	}
	if _, hasSnapshot := result.Snapshot(); hasSnapshot && err != nil {
		return result, prooferr.Classify(protocol.ErrBinding, err)
	}
	return result, err
}

func Snapshot(result transport.CommandResult, version string) (queuestatus.QueueSnapshot, error) {
	if result.Err != nil {
		return queuestatus.QueueSnapshot{}, result.Err
	}
	if snapshot, ok := result.Snapshot(); ok {
		return snapshot, nil
	}
	return queuestatus.ParseQueueSnapshot(result.Stdout, version)
}

func Groups(result transport.CommandResult) (map[string]queuestatus.Group, error) {
	if result.Err != nil {
		return nil, result.Err
	}
	return queuestatus.ParseGroups(result.Stdout)
}
