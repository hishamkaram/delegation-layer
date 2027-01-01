// Package installationupgrade coordinates one reversible preparation followed
// by one durable decision across all the roots using an installation.
package installationupgrade

import (
	"context"
	"encoding/hex"
	"errors"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/decision"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/rootcontrol"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/services"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/work"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulerhost"
	"github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/startreview"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	gateway "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/installation"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/integrations"
	"github.com/hishamkaram/delegation-layer/internal/installation/policy"
	"github.com/hishamkaram/delegation-layer/internal/installation/release"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

type Request struct {
	Root         string
	Installation activation.Installation
	Archive      release.Archive
	Once         policy.Tasks
	KeepTasks    bool // No task may be canceled, whatever the policy is.
	Continue     bool
	Login        string
	LoginTarget  string
}

type Runtime struct {
	Owners   rootcontrol.Runtime
	Services services.Runtime
	Prompt   decision.Prompt
	Login    Recovery
}

type Recovery struct {
	Check  func(context.Context, string) error
	Arm    func(context.Context, string, string) error
	Disarm func(context.Context, string, string) error
	Hosts  func(string) services.Start
}

type Report struct {
	Integrations           []integrations.Result `json:"integrations,omitempty"`
	State                  string                `json:"state"`
	Operation              string                `json:"operation_id,omitempty"`
	Phase                  activation.Phase      `json:"phase,omitempty"`
	Policy                 policy.Tasks          `json:"tasks,omitempty"`
	Active                 string                `json:"active_version,omitempty"`
	Version                string                `json:"package_version,omitempty"`
	Reason                 string                `json:"reason_code,omitempty"`
	Detail                 string                `json:"detail_code,omitempty"`
	Next                   string                `json:"next_action,omitempty"`
	Requested              []string              `json:"stop_requested,omitempty"`
	Scheduler              string                `json:"scheduler,omitempty"`
	Gateway                string                `json:"gateway,omitempty"`
	Cleanup                string                `json:"cleanup,omitempty"`
	RefusalSaveUnconfirmed bool                  `json:"refusal_save_unconfirmed,omitempty"`
}

// DownloadError keeps the operation and removal faults separate. Both
// participate in error matching, but only the first explains the operation.
type DownloadError struct {
	Primary error
	Removal error
}

func (e *DownloadError) Error() string { return "upgrade and download cleanup both failed" }

func (e *DownloadError) Unwrap() []error { return []error{e.Primary, e.Removal} }

func (r *Report) FinishDownload(primary, cleanup error) error {
	if cleanup == nil {
		return primary
	}
	if primary == nil {
		r.Reason = "download_cleanup_failed"
		return cleanup
	}
	r.Cleanup = "download_cleanup_failed"
	return &DownloadError{Primary: primary, Removal: cleanup}
}

type participant struct {
	Subject   rootcontrol.Subject `json:"subject"`
	Services  services.Snapshot   `json:"services"`
	Approved  *work.Inventory     `json:"approved,omitempty"`
	Requested []string            `json:"requested,omitempty"`
	Begun     bool                `json:"begun,omitempty"`
	Ready     bool                `json:"ready,omitempty"`
	Restored  bool                `json:"restored,omitempty"`
}

type plan struct {
	ArchiveSHA256 string          `json:"archive_sha256"`
	Before        selector.Layout `json:"before"`
	OldVersion    string          `json:"old_version,omitempty"`
	Version       string          `json:"version"`
	Policy        policy.Tasks    `json:"tasks"`
	Confirm       bool            `json:"confirm,omitempty"`
	Participants  []participant   `json:"participants"`
	Failure       string          `json:"failure,omitempty"`
	Armed         bool            `json:"armed,omitempty"`
}

type operation struct {
	runtime Runtime
	lease   *activation.Lease
	request Request
	change  activation.Change
	plan    plan
	report  Report
}

var (
	ErrWaiting     = errors.New("upgrade is waiting for a decision")
	ErrRestored    = errors.New("upgrade stopped before activation and service was restored")
	ErrNoCandidate = errors.New("no release was supplied")
)

func (o *operation) load(c *activation.Change) error {
	if o.request.Login != "" && o.request.Login != c.Operation {
		return diagnostic.LoginTarget.Wrap(activation.ErrConflict)
	}
	if o.request.Installation.Bin != "" && o.request.Installation != c.Installation {
		return diagnostic.Binding.Wrap(activation.ErrConflict)
	}
	// summary reads o.plan even on failure. Publish only a checked plan.
	var saved plan
	if err := controlrecord.DecodeStrict(c.Plan, &saved); err != nil {
		return diagnostic.PlanInvalid.Wrap(activation.ErrInvalid)
	}
	if !saved.matches(o.request.Archive) {
		return diagnostic.Package.Wrap(activation.ErrConflict)
	}
	if err := saved.validate(c); err != nil {
		return err
	}
	o.plan, o.change = saved, *c
	return nil
}

// SchedulerHandoff rechecks the durable operation under the scheduler host
// lease. A command-line operation ID alone grants no restart authority.
func SchedulerHandoff(root, id, executable string) (schedulerhost.Snapshot, error) {
	state, err := activation.Read()
	if err != nil {
		return schedulerhost.Snapshot{}, err
	}
	c := state.ForRoot(root)
	if !c.Restarting() || c.Operation != id {
		return schedulerhost.Snapshot{}, activation.ErrConflict
	}
	var o operation
	if err = o.load(c); err != nil {
		return schedulerhost.Snapshot{}, err
	}
	snapshot := o.plan.Participants[slices.Index(c.Roots, root)].Services.Scheduler
	if !snapshot.Active || snapshot.Epoch == "" || o.activePath() != executable {
		return schedulerhost.Snapshot{}, activation.ErrConflict
	}
	return snapshot, nil
}

func (p plan) validate(c *activation.Change) error {
	if !p.Policy.Valid() || !release.Stable(p.Version) || len(p.ArchiveSHA256) != 64 {
		return diagnostic.PlanInvalid.Wrap(activation.ErrInvalid)
	}
	if _, err := hex.DecodeString(p.ArchiveSHA256); err != nil {
		return diagnostic.PlanInvalid.Wrap(activation.ErrInvalid)
	}
	if p.OldVersion != "" && !release.Canonical(p.OldVersion) {
		return diagnostic.PlanInvalid.Wrap(activation.ErrInvalid)
	}
	if p.Failure != "" && !infraupgrade.ValidReason(p.Failure) {
		return diagnostic.PlanInvalid.Wrap(activation.ErrInvalid)
	}
	if err := p.validateParticipants(c.Roots); err != nil {
		return err
	}
	parent, err := selector.Parent(c.Installation)
	if err != nil {
		return diagnostic.StateRead.Wrap(errors.Join(activation.ErrInvalid, err))
	}
	if filepath.Dir(c.Target) != parent || !release.MatchesTarget(p.Version, filepath.Base(c.Target)) {
		return diagnostic.PlanTarget.Wrap(activation.ErrInvalid)
	}
	return nil
}

func (p plan) validateParticipants(roots []string) error {
	if len(p.Participants) != len(roots) {
		return diagnostic.PlanRoots.Wrap(activation.ErrInvalid)
	}
	for index, participant := range p.Participants {
		if participant.Subject.Path != roots[index] {
			return diagnostic.PlanRoots.Wrap(activation.ErrInvalid)
		}
		for _, id := range participant.Requested {
			if recordid.ValidateTaskID(id) != nil {
				return diagnostic.PlanInvalid.Wrap(activation.ErrInvalid)
			}
		}
	}
	return nil
}

func (p plan) matches(a release.Archive) bool {
	if a.Path == "" {
		return true
	}
	version, err := a.Version()
	return err == nil && version == p.Version && a.SHA256 == p.ArchiveSHA256
}

// A refusal remains authoritative for this invocation even when its
// diagnostic could not be committed for the next status read.
func (o *operation) saveFailure(phase activation.Phase) error {
	o.plan.Failure = o.report.Reason
	err := o.save(phase)
	if err != nil && startreview.StartRequiresReview(o.report.Reason) {
		o.report.RefusalSaveUnconfirmed = true
	}
	return err
}

func (o *operation) save(phase activation.Phase) error {
	// A previous Start diagnostic is not authority. Once every owner
	// has confirmed completion or release, it no longer describes the job.
	if (phase == activation.Resuming || phase == activation.Returning) && startreview.StartRequiresReview(o.plan.Failure) {
		o.plan.Failure = ""
	}
	data, err := controlrecord.MarshalCanonical(o.plan)
	if err != nil {
		return err
	}
	state := o.lease.Snapshot()
	next := o.change
	next.Phase = phase
	next.Plan = data
	state.Change = &next
	if phase == activation.Resuming {
		bind(&state, next)
	}
	if err = o.lease.Save(state); err != nil {
		return err
	}
	o.change = next
	return nil
}

func bind(s *activation.State, c activation.Change) {
	for _, root := range c.Roots {
		if _, found := s.Binding(root); found {
			continue
		}
		s.Bindings = append(s.Bindings, activation.Binding{Root: root, Installation: c.Installation})
	}
}

func (o *operation) summary() Report {
	r := o.report
	r.Policy = o.plan.Policy
	r.Operation = o.change.Operation
	r.Version = o.plan.Version
	r.Phase = o.change.Phase
	if r.Active == "" && (r.Phase == activation.Offered || r.Phase == activation.Preparing || r.Phase == activation.Returning) {
		r.Active = o.plan.OldVersion
	}
	for _, p := range o.plan.Participants {
		r.Requested = append(r.Requested, p.Requested...)
	}
	if r.State == "ready" || r.State == "restored" {
		r.Phase = ""
	}
	if r.Reason == "" {
		r.Reason = o.plan.Failure
	}
	if r.StartRefused() {
		r.Next = "stop_and_report"
	}
	return r
}

// StartRefused is guidance for an unfinished operation, never for a
// successful restoration that includes the original failure.
func (r Report) StartRefused() bool {
	return r.Phase != "" && r.Phase != activation.Offered && startreview.StartRequiresReview(r.Reason)
}

func (o *operation) relevant(s activation.State) ([]activation.Binding, error) {
	var roots []activation.Binding
	for _, b := range s.Bindings {
		if b.Installation == o.request.Installation {
			roots = append(roots, b)
			continue
		}
		if b.Root == o.request.Root || b.Installation.Bin == o.request.Installation.Bin {
			return nil, diagnostic.Binding.Wrap(activation.ErrConflict)
		}
	}
	if !slices.ContainsFunc(roots, func(b activation.Binding) bool { return b.Root == o.request.Root }) {
		roots = append(roots, activation.Binding{Root: o.request.Root, Installation: o.request.Installation})
	}
	return roots, nil
}

// Both supervisor and Gateway handoffs must stop on a proven identity
// refusal. A failed observation alone cannot establish a changed root.
func (r *Report) checkIdentity(err error) {
	if prooferr.DecisionIs(err, rootcontrol.ErrRootChanged) {
		r.Reason, r.Next = "installation_root_changed", "stop_and_report"
	}
	if changed, additional := gateway.RootFailure(err); changed {
		r.Reason, r.Next = "native_context_changed", "stop_and_report"
		if additional {
			r.Gateway = "additional_failure"
		}
	}
}

func (rt Runtime) Status(ctx context.Context, state activation.State) (Report, error) {
	if state.Change == nil {
		return Report{}, activation.ErrInvalid
	}
	o := operation{runtime: rt, report: Report{State: "pending", Next: "delegate upgrade"}}
	if err := o.load(state.Change); err != nil {
		return Report{}, err
	}
	if o.change.Phase == activation.Offered && o.plan.Policy == policy.Manual {
		o.report.Next = "delegate upgrade --continue"
	}
	check := o.checkParticipants(ctx, state)
	o.report.checkIdentity(check)
	return o.summary(), check
}

// Re-observe the same participants on replay as on passive inspection.
// A committed supervisor step cannot vouch for a later login's root.
func (o *operation) checkParticipants(ctx context.Context, state activation.State) error {
	var roots, profiles error
	for _, p := range o.plan.Participants {
		if o.change.Phase == activation.Offered {
			// No service intent exists yet. Reobserve the current registered
			// profiles without fabricating restart instructions.
			binding := slices.IndexFunc(state.Bindings, func(b activation.Binding) bool { return b.Root == p.Subject.Path })
			var registered []string
			if binding >= 0 {
				registered = state.Bindings[binding].Profiles
			}
			profiles = errors.Join(profiles, o.runtime.Services.CheckOffer(ctx, p.Subject.Path, registered, o.plan.Before.Previous))
			continue
		}
		roots = errors.Join(roots, o.runtime.Owners.Check(ctx, p.Subject))
		profiles = errors.Join(profiles, o.runtime.Services.CheckSources(ctx, p.Subject.Path, p.Services, o.activePath()))
	}
	if roots != nil && profiles != nil {
		o.report.Gateway = "additional_failure"
	}
	if roots != nil {
		o.report.Reason, o.report.Next = "installation_root_unverified", "stop_and_report"
	} else if profiles != nil {
		o.report.Reason, o.report.Next = "gateway_source_unverified", "inspect_same_profile"
	}
	return errors.Join(roots, profiles)
}
