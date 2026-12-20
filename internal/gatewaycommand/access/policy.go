package access

import (
	"context"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
)

// The SDK alone decides whether a committed profile exists and owns defaults.
// Native uses that result only to select its create-only root feature setup.
func ConnectMode(ctx context.Context, c selectedprofile.Profile, args input.Arguments) (deviceclient.AccessMode, error) {
	policy, err := c.Client.GetAccessPolicy(ctx, c.Directory)
	if err == nil {
		if args.AccessMode != "" && deviceclient.AccessMode(args.AccessMode) != policy.Mode {
			return "", deviceclient.ErrConflict
		}
		return policy.Mode, nil
	}
	if !deviceclient.IsProfileAbsent(err) {
		return "", err
	}
	if args.AccessMode != "" {
		return deviceclient.AccessMode(args.AccessMode), nil
	}
	return deviceclient.AccessUnrestricted, nil
}

func Run(ctx context.Context, c selectedprofile.Profile, args input.Arguments, response gatewayreply.Response) (gatewayreply.Response, error) {
	if args.AccessAction == "migrate" {
		migration, err := c.Client.MigrateProfile(ctx, deviceclient.ProfileMigrationOptions{ProfileDirectory: c.Directory, AcceptExecutionPolicyRemoval: args.AcceptExecutionPolicyRemoval, AdoptUnrestricted: args.AdoptUnrestricted})
		response.ProfileMigration = &migration
		if err != nil {
			return response, err
		}
	}
	policy, err := c.Client.GetAccessPolicy(ctx, c.Directory)
	if err != nil {
		return response, err
	}
	if args.AccessAction == "set" {
		policy, err = c.Client.UpdateAccessPolicy(ctx, c.Directory, policy.Revision, deviceclient.AccessMode(args.AccessMode))
		if err != nil {
			return response, err
		}
	}
	response.Access = &policy
	return accessReadiness(ctx, c, response, policy)
}

func accessReadiness(ctx context.Context, c selectedprofile.Profile, response gatewayreply.Response, policy deviceclient.AccessPolicy) (gatewayreply.Response, error) {
	if policy.Mode != deviceclient.AccessUnrestricted {
		return response, nil
	}
	local, err := c.Client.LocalContext(ctx, c.Directory)
	if err != nil {
		return response, err
	}
	_, observed, err := rootcontext.Inspect(ctx, local.DelegateRoot, c.Predicates, false)
	if err != nil {
		return response, err
	}
	if observed.RootToken != local.DelegateRootContext {
		return response, taskfault.ErrIdentityMismatch
	}
	if !slices.Contains(observed.Features, rootfeature.DevicePathContextFeature) {
		response.ExecutionReadiness = "device_path_activation_required"
		response.NextAction = "run_explicit_device_path_root_cutover"
	}
	return response, nil
}
