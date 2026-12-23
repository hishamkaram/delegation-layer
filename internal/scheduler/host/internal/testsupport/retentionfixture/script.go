package retentionfixture

import (
	"context"

	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

// ScriptedRetention records each run's context and returns the next result
// once the test releases it.
type ScriptedRetention struct {
	Started chan context.Context
	Results chan hostretention.Run
}

func NewScriptedRetention() *ScriptedRetention {
	return &ScriptedRetention{Started: make(chan context.Context, 4), Results: make(chan hostretention.Run, 4)}
}

func (r *ScriptedRetention) Config() hostretention.Config {
	return hostretention.Config{OlderThan: "30d", Run: func(ctx context.Context, beforeApply func(context.Context) error) hostretention.Run {
		if err := beforeApply(ctx); err != nil {
			if ctx.Err() != nil {
				return hostretention.Run{Outcome: hostretention.Interrupted}
			}
			return hostretention.Run{Outcome: hostretention.Fault, ReasonCode: "checkpoint_failed"}
		}
		r.Started <- ctx
		select {
		case result := <-r.Results:
			return result
		case <-ctx.Done():
			return hostretention.Run{Outcome: hostretention.Interrupted, NextAction: "rerun_prune"}
		}
	}}
}
