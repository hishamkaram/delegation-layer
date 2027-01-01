package refusal

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// StatePlacementRejected is the reason code of a state root that a task could
// write, because it overlaps the workspace or a tree its provider writes.
const StatePlacementRejected = "state_placement_rejected"

// ExecutableNotFound is the reason code of a provider whose CLI is not
// installed where the task's environment looks for it.
const ExecutableNotFound = "provider_executable_not_found"

// StateRootOverlap reports a refusal of the state root's location.
func StateRootOverlap(err error) bool {
	return prooferr.DecisionIs(err, providercontract.ErrStateRootOverlap) || prooferr.DecisionIs(err, policy.ErrRootWorkspaceOverlap)
}

// MissingExecutable names the provider CLI that no PATH entry holds.
func MissingExecutable(err error) (string, bool) {
	var missing *cli.NotFoundError
	if !errors.As(err, &missing) || errors.Is(err, prooferr.ErrUncertainDurability) {
		return "", false
	}
	return missing.Name, true
}
