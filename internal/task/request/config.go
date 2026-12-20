package request

import (
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	taskpermission "github.com/hishamkaram/delegation-layer/internal/task/permission"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
)

// TaskConfig captures requested configuration parameters.
type TaskConfig struct {
	Interactive          bool                             `json:"interactive,omitempty"`
	Model                string                           `json:"model,omitempty"`
	Effort               string                           `json:"effort,omitempty"`
	Permission           string                           `json:"permission,omitempty"`
	PermissionIntent     *taskpermission.PermissionIntent `json:"permission_intent,omitempty"`
	Budget               string                           `json:"budget,omitempty"`
	OutputSilenceTimeout string                           `json:"output_silence_timeout,omitempty"`
	NativeTimeout        string                           `json:"native_timeout,omitempty"`
	ReviewTarget         *reviewtarget.ReviewTarget       `json:"review_target,omitempty"`
}

func (request TaskConfig) ClonePermissionIntent() *taskpermission.PermissionIntent {
	if request.PermissionIntent == nil {
		return nil
	}
	copy := *request.PermissionIntent
	return &copy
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
			return TaskConfig{}, recordfault.ErrIdentityMismatch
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
