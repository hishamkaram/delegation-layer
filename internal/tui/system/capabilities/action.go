package capabilities

import (
	"context"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app"
	capabilityview "github.com/hishamkaram/delegation-layer/internal/app/capability"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

type Backend interface {
	Capabilities(string) (capabilityview.Response, error)
}

func New(backend Backend, id string) ui.Action {
	return ui.Action{ID: "capabilities", Label: "Declared capabilities", Arguments: app.Arguments{Values: commandinput.Values{Provider: id}}, Kind: session.Read, Run: func(_ context.Context, a app.Arguments) ui.Feedback {
		response, err := backend.Capabilities(a.Provider)
		c := response.Capability
		return ui.Feedback{Title: "Capabilities", Body: fmt.Sprintf("Provider: %s\nVerification: %s\nModes: %s\nOptions: %s\nContinuation: %s\nReason: %s", c.Provider, c.Verification, strings.Join(c.SupportedModes, ", "), strings.Join(c.SupportedOptions, ", "), c.Continuation, c.ReasonCode), Err: err}
	}}
}
