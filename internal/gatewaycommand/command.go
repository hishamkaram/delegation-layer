// Package gatewaycommand owns Native's Gateway command application. The SDK
// owns its profile/network, taskdir owns Native state and gatewayservice owns
// per-user service definitions. This package coordinates those public owners.
package gatewaycommand

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/connect"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/disconnect"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reconcile"
	gatewaystatus "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/status"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/access"
	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"

	gatewayoutput "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/output"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/doctor"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/foreground"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/internal/foregroundstop"
	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/workspace"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/profilepath"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

type invocation struct {
	arguments            input.Arguments
	root                 string
	profile              string
	dependencies         gatewayoptions.Dependencies
	diagnostic           io.Writer
	expectedOperation    string
	guiChild             bool
	guiSource            *guiupgrade.Source
	noNewNativeOperation bool
}

func Run(parent context.Context, a input.Arguments, rawRoot string, jsonOutput bool, stdout, stderr io.Writer, deps gatewayoptions.Dependencies) int {
	if parent == nil {
		return 1
	}
	ctx := parent
	if a.Action != "serve" && (a.Action != "connect" || !a.Foreground) {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(parent, 10*time.Minute)
		defer cancel()
	}
	if deps.Client == nil {
		deps.Client = sdk.Installed{}
	}
	response := gatewayreply.Response{SchemaVersion: 1, Command: "gateway", Action: a.Action, Online: "unknown", ExecutionReadiness: "unknown"}
	root, err := taskstatepath.ResolveRoot(rawRoot)
	if err != nil {
		return gatewayoutput.Present(response, err, jsonOutput, stdout, stderr)
	}
	profile, err := profilepath.Directory(root, a.Profile)
	response.Profile = profile
	if err != nil {
		return gatewayoutput.Present(response, err, jsonOutput, stdout, stderr)
	}
	call := invocation{arguments: a, root: root, profile: profile, dependencies: deps, diagnostic: stderr}
	if rawRoot != "" && a.Action != "connect" {
		if err = call.requireSelectedRoot(ctx); err != nil {
			return gatewayoutput.Present(response, err, jsonOutput, stdout, stderr)
		}
	}
	response, err = call.execute(ctx, response)
	if err == nil && response.GUIExitCode != nil {
		if code := gatewayoutput.Present(response, nil, jsonOutput, stdout, stderr); code != 0 {
			return code
		}
		return *response.GUIExitCode
	}
	return gatewayoutput.Present(response, err, jsonOutput, stdout, stderr)
}

func (c invocation) serveProfile() selectedprofile.Profile {
	profile := c.dependencies.Selected(c.profile)
	profile.HandoffOperation = c.arguments.HandoffOperation
	return profile
}

func (c invocation) requireSelectedRoot(ctx context.Context) error {
	local, err := c.dependencies.Client.ProfileMigrationSource(ctx, c.profile)
	if err != nil {
		if c.arguments.Action == "serve" {
			return errors.Join(err, foregroundstop.Interrupted(ctx, c.serveProfile(), c.root))
		}
		return err
	}
	if local.DelegateRoot != c.root {
		return task.ErrRequestConflict
	}
	return nil
}

func (c invocation) execute(ctx context.Context, response gatewayreply.Response) (gatewayreply.Response, error) {
	switch c.arguments.Action {
	case "connect":
		return connect.Run(ctx, c.arguments, c.root, c.profile, c.dependencies, c.diagnostic, response)
	case "status":
		return gatewaystatus.Read(ctx, c.dependencies.Selected(c.profile), response)
	case "upgrade":
		return c.upgrade(ctx, response)
	case "doctor":
		return doctor.Inspect(ctx, c.dependencies.Selected(c.profile), response)
	case "repair-context":
		return reconcile.Run(ctx, c.arguments, c.profile, c.dependencies, response)
	case "workspace":
		return workspace.Run(ctx, c.dependencies.Selected(c.profile), c.arguments, response)
	case "access":
		return access.Run(ctx, c.dependencies.Selected(c.profile), c.arguments, response)
	case "disconnect":
		return disconnect.Run(ctx, c.arguments, c.profile, c.dependencies, c.diagnostic, response)
	case "serve":
		return foreground.Serve(ctx, c.serveProfile(), response)
	case "service":
		return c.dependencies.ServiceSelection(c.profile).Run(ctx, c.arguments.ServiceAction, response)
	default:
		return response, errors.New("unsupported_gateway_action")
	}
}
