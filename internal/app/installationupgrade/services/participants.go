// Package services orchestrates the existing scheduler and Gateway owners.
// Snapshots carry restart intent, never credentials or task authority.
package services

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/schedulerhost"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/connectorlease"
	gateway "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/installation"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type Snapshot struct {
	Scheduler schedulerhost.Snapshot `json:"scheduler"`
	Gateways  []gateway.Snapshot     `json:"gateways,omitempty"`
}

type Runtime struct {
	Registry    predicate.Registry
	Environment []string
}

func (r Runtime) dependencies(executable string) options.Dependencies {
	return options.Dependencies{Client: connectorlease.Handoff{}, Executable: executable, Environment: r.Environment, Predicates: r.Registry}
}

func (r Runtime) Inspect(parent context.Context, b activation.Binding, previous string) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	host, err := schedulerhost.InspectUpgrade(ctx, b.Root, r.Registry)
	if err != nil {
		return Snapshot{}, diagnostic.SchedulerInspect.At(err)
	}
	s := Snapshot{Scheduler: host}
	executable := filepath.Join(previous, "delegate")
	if host.Active {
		resolved, resolveErr := filepath.EvalSymlinks(executable)
		if resolveErr != nil || host.Executable != resolved {
			return Snapshot{}, diagnostic.SchedulerInspect.At(errors.Join(activation.ErrConflict, resolveErr))
		}
	}
	for _, profile := range append([]string{""}, b.Profiles...) {
		g, err := gateway.Inspect(ctx, b.Root, profile, executable, r.dependencies(executable))
		if err != nil {
			return Snapshot{}, diagnostic.GatewayInspect.At(err)
		}
		if g.Profile != "" {
			s.Gateways = append(s.Gateways, g)
		}
	}
	return s, nil
}

// All captured profiles have already matched the same physical root. One
// checked profile can preserve its identity even without a supervisor.
func (r Runtime) PreserveOrigin(ctx context.Context, s Snapshot) error {
	if len(s.Gateways) == 0 {
		return nil
	}
	g := s.Gateways[0]
	return g.PreserveOrigin(ctx, r.dependencies(g.Previous))
}

func (r Runtime) CheckOffer(ctx context.Context, root string, profiles []string, previous string) error {
	executable := filepath.Join(previous, "delegate")
	var result error
	for _, profile := range append([]string{""}, profiles...) {
		result = errors.Join(result, gateway.CheckOffer(ctx, root, profile, executable, r.dependencies(executable)))
	}
	return result
}

// CheckSources observes the pending handoff without trying to start services
// or acquire connector ownership. Inspect all profiles before advising retry.
func (r Runtime) CheckSources(ctx context.Context, root string, s Snapshot, executable string) error {
	var result error
	for _, g := range s.Gateways {
		if g.Root != root || g.Profile == "" {
			return errors.Join(result, activation.ErrInvalid)
		}
		result = errors.Join(result, g.CheckSource(ctx, r.dependencies(executable), executable))
	}
	return result
}

func (r Runtime) Pause(parent context.Context, root string, s Snapshot, phase activation.Phase) error {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	if phase == activation.Preparing {
		if err := schedulerhost.PauseUpgrade(ctx, root, s.Scheduler, r.Registry); err != nil {
			return schedulerPauseFailure(err)
		}
	} else if phase != activation.Restoring {
		return activation.ErrInvalid
	}
	for _, g := range s.Gateways {
		if phase == activation.Restoring && !g.Active {
			continue
		}
		if err := gateway.Pause(ctx, g, r.dependencies(g.Previous)); err != nil {
			return diagnostic.GatewayPause.At(err)
		}
	}
	return nil
}

func schedulerPauseFailure(err error) error {
	stage := diagnostic.SchedulerPause.At(err)
	if prooferr.AnyErrorNode(err, func(node error) bool {
		fact, ok := errors.AsType[*controlfact.ControlFactError](node)
		return ok && fact != nil && prooferr.ExactCause(node, fact) && fact.ResourceKind == "scheduler" && fact.FactKind == "policy" &&
			fact.Name == "retention" && fact.ReasonCode == string(diagnostic.RetentionHandoff)
	}) {
		return diagnostic.RetentionHandoff.At(stage)
	}
	return stage
}

// Start is provided only by the recovering login. A managed connector keeps
// its existing registration. Each previously manual host is session-bound.
type Start = func(context.Context, string, []string) error

func (r Runtime) Resume(parent context.Context, root string, s Snapshot, executable, operation string, start Start) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	var result error
	s.Scheduler, result = r.scheduler(ctx, root, s.Scheduler, executable, start)
	result = diagnostic.SchedulerResume.At(result)
	for _, g := range s.Gateways {
		profileCtx, stop := context.WithTimeout(parent, time.Minute)
		result = errors.Join(result, diagnostic.GatewayResume.At(r.connector(profileCtx, root, g, executable, operation, start)))
		stop()
	}
	return s, result
}

func (r Runtime) scheduler(ctx context.Context, root string, s schedulerhost.Snapshot, executable string, start Start) (schedulerhost.Snapshot, error) {
	if !s.Active {
		return s, nil
	}
	operation, err := schedulerhost.HandoffOperation(root)
	if err != nil || operation == "" {
		return s, errors.Join(activation.ErrConflict, err)
	}
	if start != nil {
		needed, err := schedulerhost.ShouldResume(ctx, root, s, operation, r.Registry)
		if err != nil {
			return s, err
		}
		if needed {
			if err = start(ctx, executable, s.LoginArgs(root, operation)); err != nil {
				return s, err
			}
			return schedulerhost.AwaitReady(ctx, root, s, executable, operation, r.Registry)
		}
	}
	return schedulerhost.ResumeUpgrade(ctx, root, s, executable, operation, r.Registry)
}

func (r Runtime) connector(ctx context.Context, root string, g gateway.Snapshot, executable, operation string, start Start) error {
	deps := r.dependencies(executable)
	if start != nil {
		if err := gateway.PrepareLogin(ctx, g, executable, deps); err != nil {
			return err
		}
		needed, err := gateway.ShouldResume(ctx, g, deps)
		if err != nil {
			return err
		}
		if needed {
			if err = start(ctx, executable, g.LoginArgs(root, operation)); err != nil {
				return err
			}
		}
	}
	return gateway.Resume(ctx, g, executable, deps)
}
