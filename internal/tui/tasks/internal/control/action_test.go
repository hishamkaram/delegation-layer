package control

import (
	"context"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/formfixture"
)

type collectProbe struct {
	*app.Workbench
	request app.Arguments
}

func (p *collectProbe) Collect(_ context.Context, a app.Arguments) app.OperationResult {
	p.request = a
	return app.OperationResult{Code: 4, Response: controlresponse.Envelope{Command: "collect", TaskID: a.TaskID, Publication: "rejected", Liveness: "undetermined", Admission: "admitted"}}
}

func TestTaskCollectReportsRejectedOutcomeWithoutRetryOrFailure(t *testing.T) {
	backend := &collectProbe{}
	base := app.Arguments{Values: commandinput.Values{Root: t.TempDir()}}
	id := strings.Repeat("a", 32)
	action := New(backend, base, "collect", id)
	a := formfixture.Prepare(t, action, nil)
	feedback := action.Run(t.Context(), a)
	if backend.request.TaskID != id || feedback.Err != nil || !strings.Contains(feedback.Body, "Publication: rejected") {
		t.Fatalf("rejected outcome lost normal result semantics: %+v", feedback)
	}
}
