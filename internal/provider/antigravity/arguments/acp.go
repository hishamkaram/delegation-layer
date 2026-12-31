package arguments

import (
	"fmt"

	agyapproval "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/approval"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// ACP returns the launch of an interactive task. agy acp has no flags for the
// mode, model, effort and conversation, which its protocol sets, and none for
// a native timeout, which is refused here because nothing else would keep it.
func ACP(request taskspec.TaskRecord, approval string) ([]string, error) {
	if err := validateRequest(request); err != nil {
		return nil, err
	}
	if request.RequestedConfig.NativeTimeout != "" {
		return nil, fmt.Errorf("%w: --native-timeout works only for ordinary Antigravity tasks; limit an interactive task with --budget", providerpermission.ErrUnsupportedOption)
	}
	if _, err := conversation(request); err != nil {
		return nil, err
	}
	arguments := []string{"acp", "--sandbox", "--add-dir", request.CanonicalCwd}
	if approval == agyapproval.Unattended {
		arguments = append(arguments, bypassFlag)
	}
	return arguments, nil
}
