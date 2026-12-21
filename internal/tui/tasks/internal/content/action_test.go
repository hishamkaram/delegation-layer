package content

import (
	"context"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	resultpreview "github.com/hishamkaram/delegation-layer/internal/app/workbench/result"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/formfixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
)

type contentProbe struct {
	*app.Workbench
	limit int64
}

func (p *contentProbe) ReadPublishedResult(_ context.Context, _ app.Arguments, limit int64) (resultpreview.ContentPreview, error) {
	p.limit = limit
	return resultpreview.ContentPreview{Data: []byte("safe\x1b]52;c;clipboard\a answer"), TotalBytes: 100000, Truncated: true}, nil
}

func (p *contentProbe) ReadLogRange(_ context.Context, a app.Arguments) (logrange.Range, error) {
	p.limit = a.LogLimit
	return logrange.Range{Stream: a.LogStream, Offset: a.LogOffset, Data: []byte("log\x1b[2J text"), Length: 9, ObservedSize: 9}, nil
}

func TestTaskContentViewersAreBoundedExplicitAndTerminalSafe(t *testing.T) {
	backend := &contentProbe{}
	base := app.Arguments{Values: commandinput.Values{Root: t.TempDir()}}
	id := strings.Repeat("a", 32)
	result := Result(backend, base, id)
	feedback := result.Run(t.Context(), result.Arguments)
	if backend.limit != logrange.MaxBytes || feedback.Err != nil || strings.Contains(feedback.Body, "\x1b") || strings.Contains(feedback.Body, "clipboard") || !strings.Contains(feedback.Body, "Preview truncated") {
		t.Fatalf("unsafe or misleading result viewer: %+v", feedback)
	}
	logs := LogRange(backend, base, id)
	a := formfixture.Prepare(t, logs, map[string]string{"Stream": "stderr", "Limit": "4096"})
	feedback = logs.Run(t.Context(), a)
	if backend.limit != 4096 || strings.Contains(feedback.Body, "\x1b") || feedback.Err != nil || !strings.Contains(feedback.Body, "log text") {
		t.Fatalf("unsafe log viewer: %+v", feedback)
	}
	if LogRange(backend, base, "remote:"+id).Kind != session.Effect {
		t.Fatal("write-capable remote log observation was treated as a passive read")
	}
}
