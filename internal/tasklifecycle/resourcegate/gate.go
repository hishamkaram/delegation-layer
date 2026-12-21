package resourcegate

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	resourcemonitor "github.com/hishamkaram/delegation-layer/internal/resourceadmission/monitor"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcegate/internal/exectarget"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcepressure"
)

// ResourceChecker is the consumer-owned port for the resource check of one
// fresh ordinary admission. resourceadmission.Checker implements it; a nil
// option selects that native checker when a fresh admission first needs it.
type ResourceChecker interface {
	Check(ctx context.Context, resolver resourceadmission.TargetResolver) (resourceadmission.Assessment, error)
	Scope(ctx context.Context, resolver resourceadmission.TargetResolver) (resourceadmission.Scope, error)
}

// Initial holds only an assessment made for the current continuation.
type Initial struct {
	assessment *resourceadmission.Assessment
}

type Options struct {
	Resources      ResourceChecker
	ResourceGuards resourceadmission.GuardPolicy
	Supervisor     supervisorconfiguration.AdmissionOptions
	Initial        Initial
}

func (options Options) resourceChecker() ResourceChecker {
	if options.Resources != nil {
		return options.Resources
	}
	return resourcemonitor.NewChecker(options.ResourceGuards)
}

// Gate owns the invocation-local assessment of one task ID that was
// authoritatively absent when its fresh admission began. It is never
// persisted and never consulted for an existing or partial task.
type Gate struct {
	checker    ResourceChecker
	policy     resourceadmission.GuardPolicy
	store      *taskdir.Store
	taskID     string
	assessment resourceadmission.Assessment
	observed   bool
}

// taskEntryAbsent is true only for a definite absence observation. A present,
// partial, or unreadable entry belongs to the existing-task recovery path.
func taskEntryAbsent(store *taskdir.Store, id string) bool {
	exists, err := store.TaskEntryExists(id)
	return err == nil && !exists
}

// Open checks a fresh task ID before workspace and provider
// preparation. It returns no gate for an ID that is not definitely absent,
// and reuses an assessment already taken by the continuation that owns this
// dispatch instead of sampling again.
func Open(ctx context.Context, selection supervisorconfiguration.AdmissionSelection, options Options, store *taskdir.Store, id string) (*Gate, error) {
	if !taskEntryAbsent(store, id) {
		return nil, nil
	}
	gate := &Gate{checker: options.resourceChecker(), policy: options.ResourceGuards, store: store, taskID: id}
	if options.Initial.assessment != nil {
		gate.assessment, gate.observed = *options.Initial.assessment, true
		return gate, gate.refusal()
	}
	resolver := exectarget.Resolver{Selection: selection, Root: store.Root, Runtime: options.Supervisor}
	if err := gate.checkContext(ctx, resolver); err != nil {
		return gate, err
	}
	return gate, gate.refusal()
}

func (g *Gate) checkContext(ctx context.Context, resolver resourceadmission.TargetResolver) error {
	assessment, err := g.checker.Check(ctx, resolver)
	if err != nil {
		return err
	}
	g.assessment, g.observed = assessment, true
	return nil
}

// refusal refuses confirmed pressure only while the task entry is still
// definitely absent. An entry that appeared meanwhile keeps its existing flow.
func (g *Gate) refusal() error {
	err := resourcepressure.FromAssessment(g.assessment)
	if err == nil || !taskEntryAbsent(g.store, g.taskID) {
		return nil
	}
	return err
}

// Refresh re-checks the actual prepared binding just before the fresh task's
// records are written, when the earlier assessment is stale or measured a
// different execution target. An entry that appeared during preparation
// belongs to existing-task recovery, so it takes no further resource reading
// and keeps the create-once flow unchanged.
func (g *Gate) Refresh(ctx context.Context, binding supervisorref.SupervisorRef, runtime supervisorconfiguration.AdmissionOptions) error {
	if g == nil || !taskEntryAbsent(g.store, g.taskID) {
		return nil
	}
	resolver := exectarget.Resolver{Selection: supervisorconfiguration.AdmissionSelection{SavedSupervisor: &binding}, Root: g.store.Root, Runtime: runtime}
	scope, err := g.checker.Scope(ctx, resolver)
	if err != nil {
		return err
	}
	if g.observed && g.assessment.Policy() == g.policy && g.assessment.Reusable(time.Now(), scope) {
		return nil
	}
	if err = g.checkContext(ctx, resolver); err != nil {
		return err
	}
	return g.refusal()
}

// Current is the latest assessment for projection, or nil when none exists.
func (g *Gate) Current() *resourceadmission.Assessment {
	if g == nil || !g.observed {
		return nil
	}
	assessment := g.assessment
	return &assessment
}

// CheckContinuation takes the one initial assessment of a
// continuation after its predecessor is loaded and before any successor
// workspace, supervisor, or provider work. The successor ID is generated
// later by this continuation, so no task entry can exist for it yet.
func (i *Initial) CheckContinuation(ctx context.Context, selection supervisorconfiguration.AdmissionSelection, root string, options Options) (*resourceadmission.Assessment, error) {
	resolver := exectarget.Resolver{Selection: selection, Root: root, Runtime: options.Supervisor}
	assessment, err := options.resourceChecker().Check(ctx, resolver)
	if err != nil {
		return nil, err
	}
	if refusal := resourcepressure.FromAssessment(assessment); refusal != nil {
		return &assessment, refusal
	}
	i.assessment = &assessment
	return &assessment, nil
}
