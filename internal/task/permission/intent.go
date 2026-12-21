package permission

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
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

func (i *PermissionIntent) Resolve() (string, error) {
	if i == nil {
		return policy.DefaultMode, nil
	}
	if i.Policy != GatewayPermissionPolicyV2 {
		return "", fmt.Errorf("%w: unknown permission default policy", taskfault.ErrUnsupportedSchema)
	}
	if i.Requested == "" {
		return policy.ModeUnrestricted, nil
	}
	if err := policy.ValidateMode(i.Requested); err != nil {
		return "", err
	}
	return i.Requested, nil
}
