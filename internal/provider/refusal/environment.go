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

// StateRootOverlap reports an error that only refuses the state root's location.
func StateRootOverlap(err error) bool {
	return unavailableOnlyFor(providercontract.ErrStateRootOverlap, err) || prooferr.Explains(policy.ErrRootWorkspaceOverlap, err)
}

// MissingExecutable names the provider CLI that no PATH entry holds, when its
// absence is the whole error.
func MissingExecutable(err error) (string, bool) {
	var missing *cli.NotFoundError
	if !errors.As(err, &missing) || !unavailableOnlyFor(missing, err) {
		return "", false
	}
	return missing.Name, true
}

// unavailableOnlyFor reports whether reason, with the class that adapters add to
// it, is the whole error.
func unavailableOnlyFor(reason, err error) bool {
	return errors.Is(err, reason) && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(reason, cause) || errors.Is(cause, providercontract.ErrProfileUnavailable)
	})
}
