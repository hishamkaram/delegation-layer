package runtime

import (
	"slices"

	agyapproval "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/approval"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func ForCandidate(request taskspec.TaskRecord, native bool, approval string) providercontract.RuntimeCapability {
	requirements := ForRequest(request)
	if !native || approval != agyapproval.Unattended {
		requirements.RequiredFlags = slices.DeleteFunc(requirements.RequiredFlags, func(flag string) bool { return flag == "--dangerously-skip-permissions" })
	}
	if !native {
		requirements.RequiredFlags = slices.Insert(requirements.RequiredFlags, 5, "--disable-slash-commands")
	}
	return requirements
}
