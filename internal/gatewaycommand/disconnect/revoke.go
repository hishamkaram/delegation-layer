package disconnect

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/authorization"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/currentexec"
	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
)

func Run(ctx context.Context, args input.Arguments, profile string, deps gatewayoptions.Dependencies, diagnostic io.Writer, response gatewayreply.Response) (gatewayreply.Response, error) {
	local, err := deps.Client.ProfileMigrationSource(ctx, profile)
	if err != nil {
		return response, err
	}
	manager, err := deps.ServiceSelection(profile).Open(local.DelegateExecutable)
	if err != nil {
		return response, err
	}
	bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	status, err := manager.Uninstall(bounded)
	response.Service = &status
	if err != nil || !args.Revoke {
		return response, err
	}
	inactive, err := deps.Client.RuntimeInactive(ctx, profile)
	if err != nil || !inactive {
		return response, errors.Join(servicefault.ErrPending, err)
	}
	auth, finish := context.WithTimeout(ctx, 10*time.Minute)
	defer finish()
	owner, err := currentexec.Resolve(deps.Executable)
	if err != nil {
		return response, err
	}
	err = deps.Client.RevokeDevice(auth, profile, authorization.Present(diagnostic, owner, args.Headless, deps.Environment, deps.OpenBrowser))
	response.Revoked = err == nil
	return response, err
}
