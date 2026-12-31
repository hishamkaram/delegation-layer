package arguments

import (
	"fmt"
	"slices"

	agyapproval "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/approval"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// bypassFlag lets a workspace-write task work without asking.
const bypassFlag = "--dangerously-skip-permissions"

// ForCandidate returns the launch that the request needs: agy acp for an
// interactive task, and print mode for every other one.
func ForCandidate(request taskspec.TaskRecord, native bool, approval string) ([]string, error) {
	if !native && request.Mode != agycontract.ModeWorkspaceWrite {
		return nil, fmt.Errorf("%w: historical antigravity profile supports workspace-write only", agycontract.ErrUnsupportedProfile)
	}
	if request.RequestedConfig.Interactive {
		if !native {
			return nil, fmt.Errorf("%w: this Antigravity conversation cannot continue as an interactive task", agycontract.ErrUnsupportedProfile)
		}
		return ACP(request, approval)
	}
	arguments, err := Print(request)
	if err != nil {
		return nil, err
	}
	if native {
		if index := slices.Index(arguments, "--disable-slash-commands"); index >= 0 {
			arguments = append(arguments[:index], arguments[index+1:]...)
		}
		if approval == agyapproval.Unattended {
			arguments = append(arguments, bypassFlag)
		}
	}
	return arguments, nil
}
