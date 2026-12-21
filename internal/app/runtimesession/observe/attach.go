package observe

import (
	"context"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/runtimesession"
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisortime "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
)

// Attach adds the passive macOS runtime-session observation to a
// supervisor command result. It is omitted where sessions are not observable.
func Attach(parent context.Context, root string, optionsFor func() pueue.Options, result *controlresponse.Envelope) {
	if !macsession.Supported() || parent == nil || root == "" || result == nil {
		return
	}
	options := optionsFor()
	// The observation runs after the command, so it keeps the command's values
	// but not its cancellation, under its own control deadline.
	ctx, cancel := supervisortime.ControlContextWithParent(context.WithoutCancel(parent), options)
	defer cancel()
	observed, err := pueue.ObservePrivateRuntimeSession(ctx, root, options)
	result.RuntimeSession = runtimesession.Project(observed, err)
}
