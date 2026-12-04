package gatewaycommand

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func writeAccessHuman(output io.Writer, response Response) error {
	if response.Access == nil {
		return nil
	}
	_, err := fmt.Fprintf(output, "filesystem_access=%s revision=%d\n", response.Access.Mode, response.Access.Revision)
	return err
}

func validateAccessMode(mode string) error {
	return deviceclient.AccessMode(mode).Validate()
}

func (a *Arguments) validateAccess(positional []string) error {
	switch a.AccessAction {
	case "show", "migrate":
		if len(positional) != 0 {
			return errors.New("gateway access show/migrate accepts no operands")
		}
	case "set":
		if len(positional) != 1 {
			return errors.New("gateway access set requires unrestricted or workspaces")
		}
		a.AccessMode = positional[0]
		return validateAccessMode(a.AccessMode)
	default:
		return errors.New("gateway access requires show, set or migrate")
	}
	return nil
}

// The SDK alone decides whether a committed profile exists and owns defaults.
// Native uses that result only to select its create-only root feature setup.
func (c invocation) connectAccessMode(ctx context.Context) (deviceclient.AccessMode, error) {
	policy, err := c.dependencies.Client.GetAccessPolicy(ctx, c.profile)
	if err == nil {
		if c.arguments.AccessMode != "" && deviceclient.AccessMode(c.arguments.AccessMode) != policy.Mode {
			return "", deviceclient.ErrConflict
		}
		return policy.Mode, nil
	}
	if !deviceclient.IsProfileAbsent(err) {
		return "", err
	}
	if c.arguments.AccessMode != "" {
		return deviceclient.AccessMode(c.arguments.AccessMode), nil
	}
	return deviceclient.AccessUnrestricted, nil
}

func (c invocation) access(ctx context.Context, response Response) (Response, error) {
	if c.arguments.AccessAction == "migrate" {
		migration, err := c.dependencies.Client.MigrateProfile(ctx, deviceclient.ProfileMigrationOptions{ProfileDirectory: c.profile, AcceptExecutionPolicyRemoval: c.arguments.AcceptExecutionPolicyRemoval, AdoptUnrestricted: c.arguments.AdoptUnrestricted})
		response.ProfileMigration = &migration
		if err != nil {
			return response, err
		}
	}
	policy, err := c.dependencies.Client.GetAccessPolicy(ctx, c.profile)
	if err != nil {
		return response, err
	}
	if c.arguments.AccessAction == "set" {
		policy, err = c.dependencies.Client.UpdateAccessPolicy(ctx, c.profile, policy.Revision, deviceclient.AccessMode(c.arguments.AccessMode))
		if err != nil {
			return response, err
		}
	}
	response.Access = &policy
	return c.accessReadiness(ctx, response, policy)
}

func (c invocation) accessReadiness(ctx context.Context, response Response, policy deviceclient.AccessPolicy) (Response, error) {
	if policy.Mode != deviceclient.AccessUnrestricted {
		return response, nil
	}
	local, err := c.dependencies.Client.LocalContext(ctx, c.profile)
	if err != nil {
		return response, err
	}
	_, observed, err := rootContext(ctx, local.DelegateRoot, c.dependencies.Predicates, false)
	if err != nil {
		return response, err
	}
	if observed.RootToken != local.DelegateRootContext {
		return response, task.ErrIdentityMismatch
	}
	if !slices.Contains(observed.Features, task.DevicePathContextFeature) {
		response.ExecutionReadiness = "device_path_activation_required"
		response.NextAction = "run_explicit_device_path_root_cutover"
	}
	return response, nil
}
