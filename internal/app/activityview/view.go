// Package activityview shows what one task is doing now.
package activityview

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/observationdiag"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
)

// Observe reads the state through the same reader as the task list, so both
// show the same one. It is secondary to the command: a failed read is reported
// and leaves the state Unknown, or absent when the task cannot be found.
func Observe(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, report func(error)) *activity.State {
	observed, err := activity.Read(ctx, reader, id)
	if err = errors.Join(err, observed.Fault); err != nil {
		observationdiag.Report(report, fmt.Errorf("delegate: task activity observation deferred: %w", err))
	}
	if observed.State.Name == "" {
		return nil
	}
	return &observed.State
}

func WriteHuman(output *strings.Builder, state *activity.State) {
	if state == nil {
		return
	}
	fmt.Fprintf(output, "activity state=%s", state.Name)
	if state.Reason != "" {
		fmt.Fprintf(output, " reason=%s", state.Reason)
	}
	if state.LastOutputAt != "" {
		fmt.Fprintf(output, " last_output_at=%s", state.LastOutputAt)
	}
	if state.Detail != "" {
		fmt.Fprintf(output, " detail=%q", state.Detail)
	}
	output.WriteByte('\n')
}
