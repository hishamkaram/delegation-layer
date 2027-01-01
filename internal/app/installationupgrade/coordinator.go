package installationupgrade

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/services"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/integrations"
	"github.com/hishamkaram/delegation-layer/internal/installation/policy"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

// Run has one writer. A damaged or ambiguous publication stops this invocation.
// The next owner must read the decision again under the same kernel lease.
func (r Runtime) Run(ctx context.Context, q Request) (Report, error) {
	o := operation{runtime: r, request: q, report: Report{State: "preflight"}}
	err := activation.WithLease(ctx, func(l *activation.Lease) error {
		o.lease = l
		if err := o.run(ctx); err != nil {
			return err
		}
		if o.report.State == "ready" || o.report.State == "current" {
			path := o.activePath()
			if o.report.State == "current" {
				path = filepath.Join(o.plan.Before.Previous, "delegate")
			}
			items, refreshErr := integrations.RefreshSelected(ctx, path, o.report.Active)
			if refreshErr != nil {
				items = append(items, integrations.Result{Item: "Delegate skills", Status: "pending", Action: diagnostic.Summary(refreshErr, diagnostic.SkillBundle)})
			}
			o.report.Integrations = items
		}
		return nil
	})
	report := o.summary()
	report.checkIdentity(err)
	return report, err
}

func (o *operation) loadOrPrepare(ctx context.Context) error {
	state := o.lease.Snapshot()
	c := state.Change
	if c == nil {
		if o.request.Continue {
			return diagnostic.Continue.Wrap(activation.ErrConflict)
		}
		if o.request.Login != "" {
			return diagnostic.LoginTarget.Wrap(activation.ErrConflict)
		}
		return o.prepare(ctx)
	}
	if err := o.load(c); err != nil {
		return err
	}
	if c.Phase == activation.Offered {
		return o.reopenOffer(ctx)
	}
	if tasks, err := policy.Choose(o.plan.Policy, o.request.Once, o.request.KeepTasks); err != nil || tasks != o.plan.Policy {
		return diagnostic.Policy.Wrap(errors.Join(activation.ErrConflict, err))
	}
	return o.checkParticipants(ctx, state)
}

func (o *operation) run(ctx context.Context) error {
	q := o.request
	if q.LoginTarget != "" && q.Login != "" {
		c := o.lease.Snapshot().Change
		if c == nil || c.Operation != q.Login || c.Phase == activation.Offered {
			// A crash can leave a job after completion or before the
			// preparation was granted. Only remove the matching definition.
			o.report.State = "inactive"
			return o.runtime.Login.Disarm(ctx, q.Login, q.LoginTarget)
		}
		if c.Target != q.LoginTarget {
			return diagnostic.LoginTarget.Wrap(activation.ErrConflict)
		}
	}

	if err := o.loadOrPrepare(ctx); err != nil || o.report.State == "current" {
		return err
	}
	if o.change.Phase == activation.Offered {
		if err := o.start(ctx); err != nil {
			return err
		}
	}
	if o.change.Phase == activation.Preparing {
		if err := o.quiesce(ctx); err != nil {
			return o.abort(ctx, err)
		}
		if err := o.save(activation.Granted); err != nil {
			return err
		}
	}
	return o.finish(ctx)
}

func (o *operation) start(ctx context.Context) error {
	o.report.State = "waiting"
	if err := o.choose(ctx); err != nil {
		if errors.Is(err, ErrWaiting) {
			if saveErr := o.save(activation.Offered); saveErr != nil {
				return saveErr
			}
			return err
		}
		return err
	}
	if err := o.captureServices(ctx); err != nil {
		return err
	}
	if err := o.preserveOrigins(ctx); err != nil {
		o.report.Reason = "root_preflight_failed"
		return diagnostic.Origin.Wrap(err)
	}
	if err := o.arm(ctx); err != nil {
		o.report.Reason = "login_recovery_unavailable"
		return err
	}
	o.report.State = "preparing"
	return o.save(activation.Preparing)
}

func (o *operation) preserveOrigins(ctx context.Context) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	for _, p := range o.plan.Participants {
		var err error
		if p.Subject.Token != "" {
			err = o.runtime.Owners.PreserveOrigin(ctx, p.Subject)
		} else {
			err = o.runtime.Services.PreserveOrigin(ctx, p.Services)
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (o *operation) abort(ctx context.Context, cause error) error {
	if o.report.Reason == "" {
		o.report.Reason = "preparation_failed"
	}
	if err := o.saveFailure(activation.Restoring); err != nil {
		return errors.Join(cause, err)
	}
	// Caller expiry cannot be converted into permission for a new transition.
	if ctx.Err() != nil {
		return errors.Join(cause, ctx.Err())
	}
	return errors.Join(cause, o.finish(ctx))
}

func (o *operation) finish(ctx context.Context) error {
	switch o.change.Phase {
	case activation.Restoring:
		if err := o.release(ctx); err != nil {
			return err
		}
	case activation.Granted:
		if err := o.activate(ctx); err != nil {
			return err
		}
	case activation.Resuming, activation.Returning:
	case activation.Offered, activation.Preparing:
		return activation.ErrInvalid
	}
	if err := o.resume(ctx); err != nil {
		return err
	}
	// Keep the login job through the completion barrier. If cleanup is
	// interrupted the stale job may clean up only its own definition.
	state := o.lease.Snapshot()
	if err := o.checkParticipants(ctx, state); err != nil {
		return err
	}
	state.Change = nil
	if err := o.lease.Save(state); err != nil {
		return err
	}
	var result error
	o.report.State = "ready"
	o.report.Active = o.plan.Version
	if o.change.Phase == activation.Returning {
		o.report.State = "restored"
		o.report.Active = o.plan.OldVersion
		result = ErrRestored
	}
	if o.plan.Armed {
		if err := o.runtime.Login.Disarm(ctx, o.change.Operation, o.change.Target); err != nil {
			o.report.Reason = "login_cleanup_pending"
			o.report.Next = "Check the temporary login job permissions. Do not reinstall."
			return errors.Join(result, err)
		}
	}
	return result
}

func (o *operation) release(ctx context.Context) error {
	o.report.State = "restoring"
	if err := o.checkPrevious(ctx); err != nil {
		return err
	}
	var result error
	for _, p := range o.plan.Participants {
		_, abandonErr := o.owner(ctx, p, infraupgrade.UpgradeAbandon)
		result = errors.Join(result, diagnostic.Abandon.Wrap(abandonErr))
	}
	if result != nil {
		return result
	}
	// Preparing can fail before reaching a connector that already saw the
	// pause. Confirm its release while starts are still fenced. Otherwise
	// the exiting owner can be mistaken for a restart of the same executable.
	if err := o.pauseServices(ctx); err != nil {
		return err
	}
	return o.save(activation.Returning)
}

func (o *operation) activate(ctx context.Context) error {
	o.report.State = "activating"
	o.report.Active = ""
	if err := o.verify(ctx); err != nil {
		return err
	}
	if err := selector.Switch(o.lease, o.plan.Before); err != nil {
		return diagnostic.Switch.Wrap(err)
	}
	o.report.Active = o.plan.Version
	for n := range o.plan.Participants {
		p := &o.plan.Participants[n]
		if p.Ready {
			continue
		}
		if err := o.complete(ctx, *p); err != nil {
			return err
		}
		p.Ready = true
		if err := o.save(activation.Granted); err != nil {
			return err
		}
	}
	return o.save(activation.Resuming)
}

func (o *operation) complete(ctx context.Context, p participant) error {
	outcome, err := o.owner(ctx, p, infraupgrade.UpgradeComplete)
	if err != nil {
		o.report.Reason = outcome.ReasonCode
		if o.report.Reason == "" {
			o.report.Reason = "supervisor_completion_unconfirmed"
		}
		return err
	}
	if p.Subject.Token == "" {
		return nil
	}
	outcome, err = o.owner(ctx, p, infraupgrade.UpgradeReadyCurrent)
	if err != nil {
		o.report.Reason = outcome.ReasonCode
		if o.report.Reason == "" {
			o.report.Reason = "supervisor_readiness_unconfirmed"
		}
		return err
	}
	if outcome.Disposition.Kind == "" {
		return activation.ErrInvalid
	}
	return nil
}

func (o *operation) resume(ctx context.Context) error {
	o.report.State = "resuming"
	var start services.Start
	if o.request.Login != "" {
		start = o.runtime.Login.Hosts(o.change.Operation)
	}
	var result error
	for index := range o.plan.Participants {
		p := &o.plan.Participants[index]
		// A previous check cannot prove liveness in this session. Persist
		// the acknowledged host generation even if a connector is pending.
		observed, resumeErr := o.runtime.Services.Resume(ctx, p.Subject.Path, p.Services, o.activePath(), o.change.Operation, start)
		p.Services = observed
		p.Restored = resumeErr == nil
		result = errors.Join(result, resumeErr)
		if err := o.save(o.change.Phase); err != nil {
			return errors.Join(result, err)
		}
	}
	if result == nil {
		o.serviceStatus()
	}
	return result
}

func (o *operation) serviceStatus() {
	for _, p := range o.plan.Participants {
		if p.Services.Scheduler.Active {
			o.report.Scheduler = "checked"
		}
		for _, g := range p.Services.Gateways {
			if g.Active {
				o.report.Gateway = "checked"
			}
		}
	}
}
