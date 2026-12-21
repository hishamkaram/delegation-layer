package arguments

import (
	"fmt"
	"slices"

	agyapproval "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/approval"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func ForCandidate(request taskspec.TaskRecord, native bool, approval string) ([]string, error) {
	if !native && request.Mode != agycontract.ModeWorkspaceWrite {
		return nil, fmt.Errorf("%w: historical antigravity profile supports workspace-write only", agycontract.ErrUnsupportedProfile)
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
			arguments = append(arguments, "--dangerously-skip-permissions")
		}
	}
	return arguments, nil
}
