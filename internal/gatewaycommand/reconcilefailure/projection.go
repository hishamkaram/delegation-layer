package reconcilefailure

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

var (
	ErrRootContextHistory    = errors.New("root context has no validated matching startup history")
	ErrRootContextTransition = errors.New("root context reconciliation requires a completed supervisor transition")
	ErrRootContextRuntime    = errors.New("root context reconciliation requires the connector and producers offline")
	ErrRootContextEvidence   = errors.New("root context reconciliation evidence is unreadable")
)

// Observation applies the supervisor owner's rule: a
// quiescence scan that saw only clean busy work is interrupted only when this
// observation's own context ended. Otherwise each cause keeps its attribution.
func Observation(ctx context.Context, err error) error {
	if _, interrupted := supervisormaintenance.MaintenanceInterruption(err); interrupted && ctx.Err() != nil {
		return &rootContextInterruptedError{cause: err}
	}
	return Native(ctx, err)
}

// The original owner classifies the complete error after transport cleanup.
// A new sentinel sibling would invalidate that owner's whole-error decision.
type rootContextRuntimeBusyError struct{ cause error }

func (e *rootContextRuntimeBusyError) Error() string {
	return "native work prevents root context reconciliation"
}
func (e *rootContextRuntimeBusyError) Unwrap() error { return e.cause }

// rootContextInterruptedError records that the runtime observation's own
// context ended after it saw only clean busy work. Root-context projection
// keeps that decision local; profile-lock contention elsewhere retains its own
// busy guidance.
type rootContextInterruptedError struct{ cause error }

func (e *rootContextInterruptedError) Error() string {
	return "root context observation was interrupted"
}
func (e *rootContextInterruptedError) Unwrap() error { return e.cause }

type rootContextChallengeStaleError struct{ cause error }

func (e *rootContextChallengeStaleError) Error() string {
	return "root context reconciliation challenge is stale"
}
func (e *rootContextChallengeStaleError) Unwrap() error { return e.cause }

// Native preparation and confirmation share the same whole-error policy after
// their read/transport/store cleanup. SDK/profile failures retain their owner.
func Native(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if taskdir.CleanupFault(err) {
		return errors.Join(ErrRootContextEvidence, err)
	}
	if CallerInterrupted(ctx, err) {
		return err
	}
	if rootContextObservationInterrupted(err) {
		return err
	}
	if supervisormaintenance.MaintenanceBusy(err) {
		return &rootContextRuntimeBusyError{cause: err}
	}
	if onlyRootContextCause(err, task.ErrRequestConflict) {
		return &rootContextChallengeStaleError{cause: err}
	}
	for _, known := range []error{taskfault.ErrIdentityMismatch, taskdir.ErrRootContextNotRequired, ErrRootContextHistory, ErrRootContextTransition, ErrRootContextRuntime} {
		if onlyRootContextCause(err, known) {
			return err
		}
	}
	return errors.Join(ErrRootContextEvidence, err)
}

// CallerInterrupted applies the supervisor owner's attribution
// rule: a pure cancellation or deadline is this operation's interruption only
// when its own context ended. While ctx is live, the same leaves came from an
// internal bound and remain evidence about the observed resource.
func CallerInterrupted(ctx context.Context, err error) bool {
	return ctx.Err() != nil && prooferr.ContextInterruptionOnly(err)
}

// rootContextObservationInterrupted keeps an interruption already decided by
// Observation. Any joined fault defeats it.
func rootContextObservationInterrupted(err error) bool {
	var interrupted *rootContextInterruptedError
	if !errors.As(err, &interrupted) {
		return false
	}
	_, ok := supervisormaintenance.MaintenanceInterruption(err)
	return ok
}

func onlyRootContextCause(err, expected error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, expected) })
}

func TransitionOnly(err error) bool {
	return err != nil && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, upgradestate.ErrPrivateUpgradePending) || errors.Is(cause, restartstate.ErrPrivateRuntimeRestartPending)
	})
}

func Public(err error) (failure, next string, exitCode int, matched bool) {
	var busy *rootContextRuntimeBusyError
	var stale *rootContextChallengeStaleError
	var interrupted *rootContextInterruptedError
	switch {
	case errors.As(err, &interrupted):
		if rootContextObservationInterrupted(err) {
			return "gateway_operation_interrupted", "inspect_same_profile", 1, true
		}
		return "root_context_evidence_unreadable", "stop_and_report", 1, true
	case errors.As(err, &stale):
		if onlyRootContextCause(err, task.ErrRequestConflict) {
			return "root_context_challenge_stale", "prepare_root_context_reconciliation", 1, true
		}
		return "root_context_evidence_unreadable", "stop_and_report", 1, true
	case prooferr.DecisionIs(err, taskdir.ErrRootContextNotRequired):
		if !prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, taskdir.ErrRootContextNotRequired) }) {
			return "root_context_evidence_unreadable", "stop_and_report", 1, true
		}
		return "root_context_not_required", "run_gateway_doctor", 1, true
	case errors.As(err, &busy):
		if supervisormaintenance.MaintenanceBusy(err) {
			return "root_context_native_work_pending", "wait_for_native_work", 3, true
		}
		return "root_context_evidence_unreadable", "stop_and_report", 1, true
	case errors.Is(err, ErrRootContextEvidence):
		return "root_context_evidence_unreadable", "stop_and_report", 1, true
	case errors.Is(err, ErrRootContextHistory):
		return "root_context_history_unavailable", "stop_and_report", 1, true
	case errors.Is(err, ErrRootContextTransition):
		if !prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, ErrRootContextTransition) }) {
			return "root_context_evidence_unreadable", "stop_and_report", 1, true
		}
		return "root_context_transition_pending", "complete_existing_supervisor_transition", 3, true
	case errors.Is(err, ErrRootContextRuntime):
		if !prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, ErrRootContextRuntime) }) {
			return "root_context_evidence_unreadable", "stop_and_report", 1, true
		}
		return "root_context_runtime_active", "stop_gateway_service_and_producers", 3, true
	default:
		return "", "", 0, false
	}
}
