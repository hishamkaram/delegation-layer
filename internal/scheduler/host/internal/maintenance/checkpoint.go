package maintenance

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/retention"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
)

// Problem classifies a startup refusal without exposing private storage paths.
func Problem(err error) *controlfact.ControlFactError {
	reason, action := PolicyUnavailable, "stop_and_report"
	var verdict prooferr.DurabilityVerdict
	switch {
	case errors.Is(err, prooferr.ErrUncertainDurability):
		// A failed proof cannot establish a finding about the record.
		reason = PolicyUnavailable
	case errors.Is(err, protocol.ErrIdentity):
		reason = "retention_handoff_conflict"
	case errors.Is(err, errUnfinished):
		reason, action = hostretention.FinishUnconfirmed, hostretention.ReviewEvidence
	case errors.Is(err, hostretention.ErrInvalid), errors.As(err, &verdict), errors.Is(err, retention.ErrInvalidAge):
		reason = PolicyInvalid
	}
	return &controlfact.ControlFactError{ResourceKind: "scheduler", FactKind: "policy", Name: "retention", ReasonCode: reason, NextAction: action, Cause: err}
}

func WriteFailure(err error) error {
	return &controlfact.ControlFactError{ResourceKind: "scheduler", FactKind: "policy", Name: "retention", ReasonCode: hostretention.PolicyWriteUnconfirmed, NextAction: "stop_and_report", Cause: err}
}

// These codes are safe to expose even when the private storage cause is not.
const (
	PolicyInvalid     = "retention_policy_invalid"
	PolicyUnavailable = "retention_policy_unavailable"
)

// Session is prepared once by the H owner. The single cycle worker owns
// progress until joined, then the host may seal a handoff before releasing H.
type Session struct {
	journal     *taskdir.ControlDir
	previous    record
	pending     *record
	Config      hostretention.Config
	Source      hostretention.Source
	Last        *hostretention.Run
	PauseReason string
}

func load(ctx context.Context, dir *taskdir.ControlDir, rootID string) (record, error) {
	run := func(fn func(*taskdir.ControlTransaction) error) error { return dir.WithLock(ctx, fn) }
	return taskdir.ControlValue(run, func(tx *taskdir.ControlTransaction) (record, error) {
		var r record
		if err := tx.Read(taskdir.SchedulerRetentionName, &r); err != nil {
			if task.RecordAbsent(err) {
				return record{}, nil
			}
			return record{}, err
		}
		if err := r.validate(rootID); err != nil {
			return record{}, tx.Refuse(errors.Join(hostretention.ErrInvalid, err))
		}
		return r, tx.Verify(taskdir.SchedulerRetentionName, r)
	})
}

// Prepare refuses mismatched handoffs before publishing a replacement or
// changing a saved policy. Missing old-format information grants no saving.
func Prepare(ctx context.Context, dir *taskdir.ControlDir, owner Owner, req hostretention.Request) (*Session, error) {
	old, err := load(ctx, dir, owner.RootID)
	if err != nil {
		return nil, err
	}
	next, age, err := choose(old.State, owner, req)
	if err != nil {
		return nil, err
	}
	r, err := seal(next)
	if err != nil {
		return nil, err
	}
	if err = r.validate(owner.RootID); err != nil {
		return nil, err
	}
	s := &Session{journal: dir, previous: old, pending: &r, Source: next.Source}
	if age != "" {
		d, parseErr := retention.ParseAge(age)
		if parseErr != nil {
			return nil, parseErr
		}
		if req.Configure == nil {
			return nil, hostretention.ErrInvalid
		}
		s.Config = req.Configure(age, d)
		if !s.Config.Enabled() || s.Config.OlderThan != age {
			return nil, hostretention.ErrInvalid
		}
	}
	if active := next.active(); active != nil {
		s.Last, err = active.progress()
		if err != nil {
			return nil, err
		}
		s.PauseReason = next.Transfer
		if active.Started != "" {
			s.PauseReason = hostretention.FinishUnconfirmed
		}
	}
	return s, nil
}

func (s *Session) Publish(ctx context.Context) error {
	if s.pending == nil {
		return hostretention.ErrInvalid
	}
	if err := s.replace(ctx, *s.pending, waitForWrite); err != nil {
		return err
	}
	s.pending = nil
	return nil
}

type writeMode uint8

const (
	waitForWrite writeMode = iota
	waitForActivation
	tryObservation
)

// replace refuses to overwrite changed or damaged evidence, even when
// another process has bypassed H. A new reader must reprove any ambiguous
// write before treating the bytes it sees as authoritative.
func (s *Session) replace(ctx context.Context, next record, mode writeMode) error {
	lock := s.journal.WithLock
	if mode == tryObservation {
		lock = s.journal.TryWithLock
	}
	err := lock(ctx, func(tx *taskdir.ControlTransaction) error {
		// Keep storage failures distinct from the lock owner's exact
		// interrupted-wait signal, even if a nested operation waited too.
		if err := s.verifyPrevious(tx); err != nil {
			return fmt.Errorf("verify previous retention checkpoint: %w", err)
		}
		if err := tx.ReplaceSchedulerRetention(next); err != nil {
			return fmt.Errorf("replace retention checkpoint: %w", err)
		}
		return nil
	})
	if err != nil {
		var cleanup *taskdir.ControlObservationCleanupError
		if errors.As(err, &cleanup) {
			// Release only the leases still retained. Never retry publication.
			return errors.Join(err, cleanup.Release())
		}
		if mode == waitForActivation && filelease.InterruptedWait(ctx, err) {
			return ctx.Err()
		}
		return err
	}
	s.previous = next
	return nil
}

func (s *Session) verifyPrevious(tx *taskdir.ControlTransaction) error {
	if s.previous.Checksum != "" {
		return tx.Verify(taskdir.SchedulerRetentionName, s.previous)
	}
	var seen record
	err := tx.Read(taskdir.SchedulerRetentionName, &seen)
	if err == nil {
		return tx.Refuse(hostretention.ErrInvalid)
	}
	if !task.RecordAbsent(err) {
		return err
	}
	return nil
}

func (s *Session) update(ctx context.Context, p policy, mode writeMode) error {
	next := s.previous.State
	if next.active() == nil {
		return hostretention.ErrInvalid
	}
	if next.Source == hostretention.Saved {
		next.Saved = &p
	} else {
		next.Temporary = &p
	}
	return s.commit(ctx, next, mode)
}

func (s *Session) commit(ctx context.Context, next state, mode writeMode) error {
	r, err := seal(next)
	if err != nil {
		return err
	}
	if err = r.validate(next.RootID); err != nil {
		return err
	}
	return s.replace(ctx, r, mode)
}

func (s *Session) ready() *policy {
	p := s.previous.State.active()
	if s.pending != nil || s.previous.State.Transfer != "" || !p.runnable() {
		return nil
	}
	return p
}

// Transfer records only the joined session's disposition. Never rewrite a
// durable pause or turn an unconfirmed observation into a completed run.
func (s *Session) Transfer(ctx context.Context, reason string) error {
	if s.ready() == nil {
		return nil
	}
	next := s.previous.State
	next.Transfer = reason
	if reason == "" {
		next.Transfer = transferJoined
	}
	if err := s.commit(ctx, next, waitForWrite); err != nil {
		return WriteFailure(err)
	}
	return nil
}

// Begin marks activation only for the winner, after admission and before
// any history mutation. An interrupted pre-stage wait granted no authority.
func (s *Session) Begin(ctx context.Context, started time.Time) error {
	p := s.ready()
	if p == nil {
		return hostretention.ErrInvalid
	}
	candidate := *p
	candidate.Started = started.UTC().Format(time.RFC3339Nano)
	err := s.update(ctx, candidate, waitForActivation)
	if err == nil {
		return nil
	}
	if prooferr.ContextInterruptionOnly(err) {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) && !prooferr.HasCleanup(err) &&
			!errors.Is(err, prooferr.ErrUncertainDurability) && !errors.Is(err, task.ErrStageCleanup) {
			return err
		}
		// Preserve uncertainty as an independent cause even for consumers
		// that classify cancellation by inspecting the leaves of a join.
		err = errors.Join(err, errors.New("retention activation could not be verified"))
	}
	return &controlfact.ControlFactError{
		ResourceKind: "scheduler", FactKind: "policy", Name: "retention",
		ReasonCode: hostretention.StartUnconfirmed, NextAction: hostretention.ReviewEvidence, Cause: err,
	}
}

// End stores exactly one finished result. There is no separately mutable
// due timestamp. Until this succeeds the checkpoint still means "unknown".
func (s *Session) End(ctx context.Context, result hostretention.Run) error {
	p := s.previous.State.active()
	if s.pending != nil || p == nil || p.Started != result.StartedAt.UTC().Format(time.RFC3339Nano) || !hostretention.ValidRun(result) {
		return hostretention.ErrInvalid
	}
	encoded := wire.EncodeRetention(hostretention.Status{LastRun: &result})
	return s.update(ctx, policy{OlderThan: p.OlderThan, Last: encoded.LastRun}, waitForWrite)
}

// Observe records a preflight disposition with no activation. A contender
// must not queue behind the winner merely to report that it skipped.
func (s *Session) Observe(ctx context.Context, result hostretention.Run) error {
	p := s.ready()
	if p == nil || !hostretention.ValidPreflight(result) {
		return hostretention.ErrInvalid
	}
	encoded := wire.EncodeRetention(hostretention.Status{LastRun: &result})
	mode := waitForWrite
	if result.Outcome == hostretention.Skipped {
		mode = tryObservation
	}
	return s.update(ctx, policy{OlderThan: p.OlderThan, Last: encoded.LastRun}, mode)
}
