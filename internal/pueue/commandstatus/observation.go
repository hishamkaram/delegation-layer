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
		return &transientObservationError{errors.Join(classified, ErrStatusTransient)}
	}
	return classified
}

// A transient observation owns its command error, including any parser
// diagnostics. A later lease or storage error must stay outside that branch.
type transientObservationError struct{ error }

func (e *transientObservationError) Unwrap() error { return e.error }

func transientStatusCommandError(err error) bool {
	if errors.Is(err, protocol.ErrControlLimit) || prooferr.HasCleanup(err) {
		return false
	}
	completion := commandclass.Classify(err)
	if completion.Kind != commandclass.Errno {
		return completion.Kind == commandclass.Exit
	}
	n := completion.Errno
	return n == syscall.EAGAIN || n == syscall.EMFILE || n == syscall.ENFILE || n == syscall.ENOMEM
}

// TransientOnly requires one completed transient command. Queue observation
// can add one ErrUnknown of its own. An EOF within the command may describe
// an empty status stream, while an EOF joined afterwards is a separate fault.
func TransientOnly(err error) bool {
	var status *transientObservationError
	if !errors.As(err, &status) || status == nil || prooferr.HasCleanup(err) ||
		transport.PendingFrom(err) != nil || errors.Is(err, protocol.ErrControlLimit) {
		return false
	}
	seen := transientBranches{status: status}
	return seen.accept(err) && seen.command
}

type transientBranches struct {
	status  *transientObservationError
	command bool
	unknown bool
}

func (seen *transientBranches) accept(err error) bool {
	// Stop at the exact classified branch, never at a join containing it.
	if prooferr.ExactCause(err, seen.status) {
		if seen.command {
			return false
		}
		seen.command = true
		return true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		for _, cause := range causes {
			if !seen.accept(cause) {
				return false
			}
		}
		return len(causes) != 0
	}
	if child := errors.Unwrap(err); child != nil {
		return seen.accept(child)
	}
	if seen.unknown || !prooferr.ExactCause(err, protocol.ErrUnknown) {
		return false
	}
	seen.unknown = true
	return true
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
