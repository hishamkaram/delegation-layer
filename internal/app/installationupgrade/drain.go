package installationupgrade

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/decision"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/rootcontrol"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/work"
	"github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/startreview"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/policy"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func (o *operation) queue() work.Runtime {
	c := o.runtime.Owners.Control(o.plan.Before.Previous, o.plan.Before.SupervisorDir())
	c.Options.CoordinatedUpgrade = upgradestate.UpgradeOperationID(o.change.Operation)
	return work.Runtime{Options: c.Options, Lookup: c.Lookup, Registry: o.runtime.Owners.Registry}
}

func (o *operation) inspect(parent context.Context, root string) (work.Inventory, error) {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	inventory, err := o.queue().Inspect(ctx, root)
	return inventory, diagnostic.Inventory.Wrap(err)
}

func (o *operation) owner(ctx context.Context, p participant, action infraupgrade.UpgradeAction) (infraupgrade.UpgradeOutcome, error) {
	before := o.plan.Before
	// A cold drain may start the saved daemon. The same helper must own
	// its Wait across completion. Only the daemon pair changes at grant.
	q := rootcontrol.Request{Subject: p.Subject, Directory: o.change.Target, Supervisor: before.SupervisorDir(), Action: action, Operation: o.change.Operation}
	if action == infraupgrade.UpgradeAbandon && len(before.Loose) == 0 {
		q.Directory = before.Previous
	}
	if action == infraupgrade.UpgradeComplete || action == infraupgrade.UpgradeReadyCurrent {
		q.Supervisor = o.change.Target
	}
	out, err := o.runtime.Owners.Apply(ctx, q)
	if err != nil && startreview.StartRequiresReview(out.ReasonCode) {
		o.report.Reason = out.ReasonCode
		// Preparation errors are saved by abort. Retain only the diagnosis,
		// never a substitute for the supervisor's own recovery decision.
		if (o.change.Phase == activation.Granted || o.change.Phase == activation.Restoring) && o.plan.Failure != out.ReasonCode {
			err = errors.Join(err, o.saveFailure(o.change.Phase))
		}
	}
	return out, err
}

func (o *operation) beginOwners(ctx context.Context) error {
	for i := range o.plan.Participants {
		p := &o.plan.Participants[i]
		if p.Begun {
			continue
		}
		if outcome, err := o.owner(ctx, *p, infraupgrade.UpgradeBegin); err != nil {
			if outcome.Validate() == nil && o.report.Reason == "" {
				o.report.Detail = outcome.ReasonCode
			}
			o.report.Reason = cmp.Or(o.report.Reason, "supervisor_preparation_failed")
			return err
		}
		p.Begun = true
		if err := o.save(activation.Preparing); err != nil {
			return err
		}
	}
	return nil
}

func (o *operation) pauseServices(ctx context.Context) error {
	for _, p := range o.plan.Participants {
		if err := o.runtime.Services.Pause(ctx, p.Subject.Path, p.Services, o.change.Phase); err != nil {
			return err
		}
	}
	return nil
}

func (o *operation) quiesce(ctx context.Context) error {
	if err := o.beginOwners(ctx); err != nil {
		return err
	}
	if err := o.pauseServices(ctx); err != nil {
		o.report.Reason = "service_pause_failed"
		return err
	}
	if err := o.confirm(ctx); err != nil {
		return err
	}
	if err := o.revalidate(ctx); err != nil {
		return err
	}
	for index := range o.plan.Participants {
		if err := o.drain(ctx, &o.plan.Participants[index]); err != nil {
			return err
		}
	}
	// Recheck each owner after every participant has drained. No bootstrap
	// lock is held while waiting or asking a lifetime owner to stop a task.
	for _, p := range o.plan.Participants {
		if _, err := o.owner(ctx, p, infraupgrade.UpgradeCheck); err != nil {
			return diagnostic.Drain.Wrap(err)
		}
	}
	return o.revalidate(ctx)
}

// Check the full installation before sending even the first stop.
func (o *operation) confirm(ctx context.Context) error {
	if !o.plan.Confirm || o.plan.Policy != policy.Cancel {
		return nil
	}
	var all work.Inventory
	changed := false
	for index := range o.plan.Participants {
		p := &o.plan.Participants[index]
		if p.Subject.Token == "" {
			continue
		}
		now, err := o.inspect(ctx, p.Subject.Path)
		if err != nil {
			return err
		}
		changed = changed || p.Approved == nil || !decision.Covers(*p.Approved, now)
		p.Approved = &now
		all.Running = append(all.Running, now.Running...)
		all.Queued = append(all.Queued, now.Queued...)
	}
	if !changed {
		return nil
	}
	if err := o.ask(all); err != nil {
		o.report.Reason = "task_selection_changed"
		return err
	}
	return o.save(activation.Preparing)
}

func (o *operation) drain(ctx context.Context, p *participant) error {
	if p.Subject.Token == "" {
		return nil
	}
	for {
		outcome, err := o.owner(ctx, *p, infraupgrade.UpgradeCheck)
		if err == nil {
			return nil
		}
		if !busy(outcome, err) {
			o.report.Reason = outcome.ReasonCode
			return err
		}
		if o.plan.Policy == policy.Manual {
			return ErrWaiting
		}
		if o.plan.Policy == policy.Cancel {
			if err = o.stopTasks(ctx, p); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return diagnostic.Drain.Wrap(ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

func busy(out infraupgrade.UpgradeOutcome, err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool { return prooferr.ExactCause(cause, rootcontrol.ErrPending) }) && out.Report.Phase == infraupgrade.UpgradeDraining && (out.Condition == infraupgrade.UpgradePending || out.Condition == infraupgrade.UpgradeBusy) && out.ReasonCode == ""
}

func (o *operation) stopTasks(ctx context.Context, p *participant) error {
	current, err := o.inspect(ctx, p.Subject.Path)
	if err != nil {
		return err
	}
	if o.plan.Confirm && (p.Approved == nil || !decision.Covers(*p.Approved, current)) {
		o.report.Reason = "task_selection_changed"
		return ErrWaiting
	}
	for _, id := range current.IDs() {
		if slices.Contains(p.Requested, id) {
			continue
		}
		if err = o.stop(ctx, p.Subject.Path, id); err != nil {
			return err
		}
		p.Requested = append(p.Requested, id)
		if err = o.save(activation.Preparing); err != nil {
			return err
		}
	}
	return nil
}

func (o *operation) stop(parent context.Context, root, id string) error {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	return diagnostic.Cancel.Wrap(o.queue().Cancel(ctx, root, id))
}
