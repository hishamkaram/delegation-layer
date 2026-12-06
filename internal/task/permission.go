package task

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
)

const (
	GatewayPermissionPolicyV2       = "gateway-v2"
	GatewayPermissionDefaultFeature = "gateway-permission-default-v2"
)

// PermissionIntent preserves the request before Native applies its named
// default. A nil intent is the historical local/Gateway default contract.
type PermissionIntent struct {
	Policy    string `json:"policy"`
	Requested string `json:"requested"`
}

func (request TaskConfig) ClonePermissionIntent() *PermissionIntent {
	if request.PermissionIntent == nil {
		return nil
	}
	copy := *request.PermissionIntent
	return &copy
}

func (i *PermissionIntent) Resolve() (string, error) {
	if i == nil {
		return policy.DefaultMode, nil
	}
	if i.Policy != GatewayPermissionPolicyV2 {
		return "", fmt.Errorf("%w: unknown permission default policy", ErrUnsupportedSchema)
	}
	if i.Requested == "" {
		return policy.ModeUnrestricted, nil
	}
	if err := policy.ValidateMode(i.Requested); err != nil {
		return "", err
	}
	return i.Requested, nil
}

// ResolveRequestedPermission is shared by named and automatic admission.
// It returns a detached configuration and never mutates its caller's intent.
func ResolveRequestedPermission(request TaskConfig) (TaskConfig, error) {
	if request.PermissionIntent != nil {
		intent := *request.PermissionIntent
		request.PermissionIntent = &intent
		resolved, err := intent.Resolve()
		if err != nil {
			return TaskConfig{}, err
		}
		if request.Permission != "" && request.Permission != resolved {
			return TaskConfig{}, ErrIdentityMismatch
		}
		request.Permission = resolved
	} else if request.Permission == "" {
		request.Permission = policy.DefaultMode
	}
	if err := policy.ValidateMode(request.Permission); err != nil {
		return TaskConfig{}, err
	}
	return request, nil
}
