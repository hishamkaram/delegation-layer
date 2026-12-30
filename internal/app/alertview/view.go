// Package alertview shows a task's question alerts and the saved choice.
package alertview

import (
	"context"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/alerts/setting"
	"github.com/hishamkaram/delegation-layer/internal/alerts/summary"
	"github.com/hishamkaram/delegation-layer/internal/app/observationdiag"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
)

// Observe is secondary to the command: a failed read is reported and shows
// nothing. The state must be read first, so a record missing here was still
// missing while the runner worked.
func Observe(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, state *activity.State, report func(error)) *summary.View {
	if state == nil {
		return nil
	}
	history, err := reader.ReadTaskAlerts(ctx, id)
	if err != nil {
		observationdiag.Report(report, fmt.Errorf("delegate: question alert observation deferred: %w", err))
		return nil
	}
	return summary.Resolve(history, state.RunnerActive())
}

func WriteSummary(output *strings.Builder, view *summary.View) {
	if view == nil {
		return
	}
	output.WriteString("alerts")
	if view.Desktop != "" {
		fmt.Fprintf(output, " desktop=%s command=%s", view.Desktop, view.Command)
	}
	if view.Problem != "" {
		fmt.Fprintf(output, " problem=%s", view.Problem)
	}
	if view.Omitted != 0 {
		fmt.Fprintf(output, " omitted_questions=%d", view.Omitted)
	}
	output.WriteByte('\n')
	for _, question := range view.Questions {
		fmt.Fprintf(output, "alert request=%s question=%d waiting=%t desktop=%s command=%s", question.RequestID, question.Question, question.Waiting, question.Desktop, question.Command)
		if question.Waiting && (question.Desktop.Trouble() || question.Command.Trouble()) {
			output.WriteString(` note="an alert may not have reached you; the task still waits for your answer"`)
		}
		output.WriteByte('\n')
	}
}

func WriteSetting(output *strings.Builder, saved *setting.Setting) {
	if saved == nil {
		return
	}
	desktop := summary.Off
	if saved.Desktop {
		desktop = summary.On
	}
	fmt.Fprintf(output, "alerts desktop=%s", desktop)
	if saved.Command == nil {
		output.WriteString(" command=off\n")
		return
	}
	fmt.Fprintf(output, " command=%q timeout=%s\n", saved.Command.Executable, saved.Command.Timeout)
}
