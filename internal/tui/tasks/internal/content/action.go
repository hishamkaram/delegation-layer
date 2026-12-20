package content

import (
	"context"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app"
	resultpreview "github.com/hishamkaram/delegation-layer/internal/app/workbench/result"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/readback"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/scope"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/taskfield"
	"github.com/hishamkaram/delegation-layer/internal/tui/terminal"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uifield "github.com/hishamkaram/delegation-layer/internal/tui/ui/field"
)

type Backend interface {
	ReadPublishedResult(context.Context, app.Arguments, int64) (resultpreview.ContentPreview, error)
	ReadLogRange(context.Context, app.Arguments) (logrange.Range, error)
}

func Result(backend Backend, base app.Arguments, id string) ui.Action {
	a := scope.Defaults(base, "status")
	a.TaskID = id
	return taskfield.ExactID(ui.Action{
		ID: "task-result", Label: "Published result", Arguments: a, Kind: session.Read,
		Description:    "Show a bounded prefix only after complete payload validation. This never collects, repairs or indexes provider content.",
		Reconciliation: func(a app.Arguments) []string { return readback.Command(a, "status", a.TaskID) },
		Run: func(ctx context.Context, a app.Arguments) ui.Feedback {
			value, err := backend.ReadPublishedResult(ctx, a, logrange.MaxBytes)
			feedback := ui.Feedback{Title: "Published result", Err: err}
			if err == nil {
				feedback.Body = fmt.Sprintf("%d bytes retained of %d verified bytes\n\n%s", len(value.Data), value.TotalBytes, terminal.Safe(string(value.Data)))
				if value.Truncated {
					feedback.Body += "\n\n[Preview truncated; the full published artifact remains with its owner.]"
				}
			}
			return feedback
		},
	}, id)
}

func LogRange(backend Backend, base app.Arguments, id string) ui.Action {
	a := scope.Defaults(base, "logs")
	a.TaskID, a.LogStream, a.LogLimit = id, "stdout", logrange.MaxBytes
	result := ui.Action{
		ID: "task-log-view", Label: "Open provider log range", Description: "Provider logs may contain private content. Read an explicit bounded range; no following, indexing or implicit collection. A live range is not a final result.", Arguments: a, Kind: session.Read,
		Fields: []ui.Field{
			uifield.Text("Stream", "stdout or stderr", "stdout", func(a *app.Arguments, s string) { a.LogStream = s }),
			uifield.Integer("Offset", "start byte offset", 0, func(a *app.Arguments, n int64) { a.LogOffset, a.LogOffsetSet = n, true }),
			uifield.Integer("Limit", "positive, at most65536 bytes", logrange.MaxBytes, func(a *app.Arguments, n int64) { a.LogLimit = n }),
			uifield.Text("Cursor", "optional native object/offset guard from a previous range", "", func(a *app.Arguments, s string) { a.LogCursor = s }),
		}, Reconciliation: func(a app.Arguments) []string { return readback.Command(a, "logs", a.TaskID) },
		Run: func(ctx context.Context, a app.Arguments) ui.Feedback {
			value, err := backend.ReadLogRange(ctx, a)
			feedback := ui.Feedback{Title: "Provider log range (private content)", Err: err}
			if err == nil {
				feedback.Body = fmt.Sprintf("%s offset%d • %d/%d bytes • sealed=%t\nCursor: %s\n\n%s", value.Stream, value.Offset, value.Length, value.ObservedSize, value.Sealed, value.Cursor, terminal.Safe(string(value.Data)))
			}
			return feedback
		},
	}
	if id == "" || strings.HasPrefix(id, "remote:") {
		// Origin observation and network/maintenance lifetime are existing
		// remote effects, not a passive local byte-range read.
		result.Kind = session.Effect
	}
	return taskfield.ExactID(result, id)
}
