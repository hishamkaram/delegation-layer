package form

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

type PreviewResult struct {
	form    *State
	version uint64
	value   ui.Preview
	err     error
}

func (f *State) startPreview(tracker *session.Tracker, publish func(tea.Msg), complete func(uint64, error)) {
	if f == nil || f.action.Preview == nil || f.previewing {
		return
	}
	f.previewing = true
	ctx, cancel := context.WithCancel(tracker.ReadContext())
	f.cancelPreview = cancel
	request, version, preview := f.prepared, f.previewVersion, f.action.Preview
	_, err := tracker.Start(session.Read, session.Reference{Description: "resolve request preview"}, func(context.Context) error {
		defer cancel()
		value, previewErr := preview(ctx, request)
		publish(PreviewResult{form: f, version: version, value: value, err: previewErr})
		return nil
	}, complete)
	if err != nil {
		f.previewing = false
		f.preview = false
		f.problem = err.Error()
	}
}

func (f *State) PreviewDone(msg PreviewResult) {
	if f == nil || f != msg.form || f.previewVersion != msg.version || !f.previewing {
		return
	}
	f.previewing = false
	if msg.err != nil {
		f.preview = false
		f.problem = msg.err.Error()
		return
	}
	f.prepared = msg.value.Arguments
	f.previewSummary = msg.value.Summary
}
