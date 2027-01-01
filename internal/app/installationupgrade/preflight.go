package installationupgrade

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/mod/semver"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/work"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/policy"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
)

func (o *operation) prepare(ctx context.Context) error {
	request := o.request
	state := o.lease.Snapshot()
	if request.Archive.Path == "" {
		return ErrNoCandidate
	}
	version, err := request.Archive.Version()
	if err != nil {
		return err
	}
	o.plan.Version = version
	o.plan.ArchiveSHA256 = request.Archive.SHA256
	before, err := o.runtime.Owners.Previous(ctx, request.Installation, request.Root)
	if err != nil {
		return err
	}
	o.plan.Before = before
	if before.Previous != "" {
		current, probeErr := before.Probe(ctx)
		if probeErr != nil {
			return probeErr
		}
		o.plan.OldVersion = current
		o.report.Active = current
		if current == version && !before.External {
			o.report.State = "current"
			return nil
		}
		if semver.Compare("v"+current, "v"+version) > 0 {
			return diagnostic.Downgrade.Wrap(activation.ErrConflict)
		}
	}
	bindings, err := o.relevant(state)
	if err != nil {
		return err
	}
	tasks, err := policy.Choose(state.Preference(request.Installation.Bin), request.Once, request.KeepTasks)
	if err != nil {
		return diagnostic.Policy.Wrap(err)
	}
	o.plan.Policy = tasks
	o.plan.Confirm = tasks == policy.Ask
	if err = o.capture(ctx, bindings); err != nil {
		return err
	}
	if err = o.installCandidate(ctx); err != nil {
		return err
	}
	return o.save(activation.Offered)
}

func (o *operation) installCandidate(ctx context.Context) error {
	id, err := randomid.NewRandomID()
	if err != nil {
		return err
	}
	parent, err := selector.Prepare(o.request.Installation)
	if err != nil {
		return diagnostic.Prepare.Wrap(err)
	}
	target, err := o.request.Archive.Prepare(ctx, parent)
	if err != nil {
		o.report.Reason = "release_verification_failed"
		return err
	}
	o.change.Target = target
	o.change.Operation = "upgrade-v1:" + id
	o.change.Installation = o.request.Installation
	return o.verify(ctx)
}

func (o *operation) verify(ctx context.Context) error {
	return selector.VerifyVersion(ctx, o.change.Target, o.plan.Version)
}

func (o *operation) capture(ctx context.Context, bindings []activation.Binding) error {
	participants := make([]participant, 0, len(bindings))
	roots := make([]string, 0, len(bindings))
	for _, b := range bindings {
		subject, err := o.runtime.Owners.Inspect(ctx, b.Root, o.plan.Before.SupervisorDir())
		if err != nil {
			o.report.Reason = "root_preflight_failed"
			return err
		}
		participants = append(participants, participant{Subject: subject})
		roots = append(roots, b.Root)
	}
	if len(o.change.Roots) > 0 && !slices.Equal(o.change.Roots, roots) {
		return diagnostic.Roots.Wrap(activation.ErrConflict)
	}
	o.change.Roots = roots
	o.plan.Participants = participants
	return nil
}

// Service intent belongs to the accepted update. During extraction and
// a prompt, a user may start or stop services without changing the roots
// or the set of tasks they agreed to cancel.
func (o *operation) captureServices(ctx context.Context) error {
	bindings, err := o.relevant(o.lease.Snapshot())
	if err != nil || len(bindings) != len(o.plan.Participants) {
		return diagnostic.Roots.Wrap(errors.Join(activation.ErrConflict, err))
	}
	for i, b := range bindings {
		p := &o.plan.Participants[i]
		if p.Subject.Path != b.Root {
			return diagnostic.Roots.Wrap(activation.ErrConflict)
		}
		snapshot, err := o.runtime.Services.Inspect(ctx, b, o.plan.Before.Previous)
		if err != nil {
			o.report.Reason = "service_preflight_failed"
			return err
		}
		p.Services = snapshot
	}
	return nil
}

func (o *operation) revalidate(ctx context.Context) error {
	if err := o.checkPrevious(ctx); err != nil {
		return err
	}
	return o.verify(ctx)
}

func (o *operation) checkPrevious(ctx context.Context) error {
	current, err := o.runtime.Owners.Previous(ctx, o.change.Installation, o.change.Roots[0])
	if err != nil || current.Previous != o.plan.Before.Previous || current.External != o.plan.Before.External || current.Supervisor != o.plan.Before.Supervisor || !slices.Equal(current.Loose, o.plan.Before.Loose) {
		if err != nil {
			return errors.Join(selector.ErrConflict, err)
		}
		return diagnostic.Previous.Wrap(selector.ErrConflict)
	}
	return nil
}

func (o *operation) reopenOffer(ctx context.Context) error {
	if o.request.Login != "" {
		return diagnostic.LoginTarget.Wrap(activation.ErrConflict)
	}
	if o.request.Once != "" || o.request.KeepTasks {
		tasks, err := policy.Choose(o.plan.Policy, o.request.Once, o.request.KeepTasks)
		if err != nil {
			return diagnostic.Policy.Wrap(err)
		}
		o.plan.Policy = tasks
		o.plan.Confirm = tasks == policy.Ask
	}
	if o.request.Continue && o.plan.Policy != policy.Manual {
		return diagnostic.Manual.Wrap(activation.ErrConflict)
	}
	if err := o.checkPrevious(ctx); err != nil {
		return err
	}
	if err := o.recoverOffer(ctx); err != nil {
		return err
	}
	o.request.Installation = o.change.Installation
	o.request.Root = o.change.Roots[len(o.change.Roots)-1]
	bindings, err := o.relevant(o.lease.Snapshot())
	if err != nil {
		return err
	}
	return o.capture(ctx, bindings)
}

// Only an unstarted offer may be re-staged. load already matched the
// installation, version, distribution digest and release directory.
func (o *operation) recoverOffer(ctx context.Context) error {
	if _, err := os.Lstat(o.change.Target); errors.Is(err, os.ErrNotExist) {
		o.report.Reason = "offer_release_missing"
		o.report.Next = "delegate upgrade --discard-offer " + o.change.Operation
		if o.request.Archive.Path == "" {
			return err
		}
		if err = o.request.Archive.RestoreOffer(ctx, o.change.Target); err != nil {
			return err
		}
		o.report.Reason = ""
		o.report.Next = ""
	} else if err != nil {
		return err
	}
	return o.verify(ctx)
}

func DiscardOffer(ctx context.Context, id string) (Report, error) {
	report := Report{Operation: id}
	err := activation.WithLease(ctx, func(l *activation.Lease) error {
		s := l.Snapshot()
		c := s.Change
		switch {
		case c == nil:
			return diagnostic.NoOffer.Wrap(activation.ErrConflict)
		case c.Operation != id:
			return diagnostic.WrongOffer.Wrap(activation.ErrConflict)
		case c.Phase != activation.Offered:
			return diagnostic.Started.Wrap(activation.ErrConflict)
		}
		o := operation{lease: l}
		if err := o.load(c); err != nil {
			return err
		}
		if o.plan.Armed {
			return diagnostic.Started.Wrap(activation.ErrConflict)
		}
		for _, p := range o.plan.Participants {
			if p.Begun || p.Ready || p.Restored || len(p.Requested) != 0 {
				return diagnostic.Started.Wrap(activation.ErrConflict)
			}
		}
		s.Change = nil
		return l.Save(s)
	})
	if err == nil {
		report.State = "withdrawn"
	}
	return report, err
}

func (o *operation) choose(ctx context.Context) error {
	if o.plan.Before.Previous == "" {
		return nil
	}
	switch o.plan.Policy {
	case policy.Cancel, policy.Wait:
		return nil
	case policy.Manual:
		if !o.request.Continue {
			o.report.Next = "delegate upgrade --continue"
			return ErrWaiting
		}
	case policy.Ask:
	}
	inventory, err := o.inventory(ctx)
	if err != nil {
		return err
	}
	if o.plan.Policy == policy.Manual {
		if len(inventory.IDs()) > 0 {
			o.report.Next = "Finish or cancel remaining tasks, then run delegate upgrade --continue"
			return ErrWaiting
		}
		return nil
	}
	return o.ask(inventory)
}

func (o *operation) ask(inventory work.Inventory) error {
	choice, err := o.runtime.Prompt.Ask(inventory)
	if err != nil {
		return diagnostic.Prompt.Wrap(err)
	}
	if choice == "" {
		o.report.Next = "delegate upgrade --ask"
		return ErrWaiting
	}
	o.plan.Policy = choice
	o.plan.Confirm = choice == policy.Cancel
	return nil
}

func (o *operation) inventory(ctx context.Context) (work.Inventory, error) {
	var all work.Inventory
	for index := range o.plan.Participants {
		p := &o.plan.Participants[index]
		if p.Subject.Token == "" {
			continue
		}
		inv, err := o.inspect(ctx, p.Subject.Path)
		if err != nil {
			return work.Inventory{}, err
		}
		p.Approved = &inv
		all.Running = append(all.Running, inv.Running...)
		all.Queued = append(all.Queued, inv.Queued...)
	}
	return all, nil
}

func (o *operation) arm(ctx context.Context) error {
	if o.plan.Before.Previous == "" {
		return nil
	}
	for _, p := range o.plan.Participants {
		if manualService(p) {
			if err := o.runtime.Login.Check(ctx, o.change.Target); err != nil {
				return diagnostic.LoginCheck.Wrap(err)
			}
			break
		}
	}
	if err := o.runtime.Login.Arm(ctx, o.change.Operation, o.change.Target); err != nil {
		return diagnostic.LoginArm.Wrap(err)
	}
	o.plan.Armed = true
	return nil
}

func manualService(p participant) bool {
	if p.Services.Scheduler.Active {
		return true
	}
	for _, g := range p.Services.Gateways {
		if g.Active && !g.Managed {
			return true
		}
	}
	return false
}

func (o *operation) activePath() string {
	if o.change.Phase == activation.Returning {
		return filepath.Join(o.plan.Before.Previous, "delegate")
	}
	return filepath.Join(o.change.Target, "delegate")
}
