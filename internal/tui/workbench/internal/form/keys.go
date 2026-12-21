package form

import (
	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

type Submission struct {
	Action  ui.Action
	Request app.Arguments
}

type Result struct {
	Close  bool
	Submit *Submission
	Cmd    tea.Cmd
}

func (f *State) Key(key tea.KeyPressMsg, tracker *session.Tracker, publish func(tea.Msg), complete func(uint64, error)) Result {
	switch key.String() {
	case "esc":
		if f.preview {
			if f.cancelPreview != nil {
				f.cancelPreview()
			}
			f.previewVersion++
			f.previewing = false
			f.preview = false
		} else {
			return Result{Close: true}
		}
		return Result{}
	case "enter":
		if f.preview && !f.previewing {
			return Result{Close: true, Submit: &Submission{Action: f.action, Request: f.prepared}}
		}
	}
	if f.previewing {
		return Result{}
	}
	if f.preview {
		var cmd tea.Cmd
		f.previewViewport, cmd = f.previewViewport.Update(key)
		return Result{Cmd: cmd}
	}
	cmd := f.Input(key)
	if f.preview {
		f.startPreview(tracker, publish, complete)
	}
	return Result{Cmd: cmd}
}
