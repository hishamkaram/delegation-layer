package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	pievent "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/event"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

const (
	unanswered = "A Pi extension asked a question. Delegate never answers for a person, and Pi may be waiting for the extension: "
	// maxTitleBytes keeps the title in the same notice as the text before it.
	maxTitleBytes = display.MaxSummaryBytes - len(unanswered)
)

// extensionRequest shows a question that nobody answers, and what an
// extension reports as a problem. The rest decorates a screen that does not
// exist.
func extensionRequest(line providerjson.Value, emit display.Emit) error {
	_, awaited, err := pievent.DecodeDialog(line)
	if err != nil {
		return err
	}
	fields, err := line.Object("title", "message", "notifyType")
	if err != nil {
		return err
	}
	if awaited {
		title, truncated, titleErr := field.Text(fields, "title", maxTitleBytes)
		if titleErr != nil {
			return titleErr
		}
		return emit(display.Output{Kind: display.KindNotice, Notice: &display.Notice{Level: display.Warning, Text: unanswered + title, Truncated: truncated}})
	}
	kind, _, err := field.Text(fields, "notifyType", display.MaxNameBytes)
	if err != nil {
		return err
	}
	switch level := display.Level(kind); level {
	case display.Warning, display.Error:
		return field.Notice(level, fields, line, "message", emit)
	default:
		return nil
	}
}
