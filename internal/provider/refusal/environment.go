package refusal

import (
	"errors"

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

// StateRootOverlap reports an error that only refuses a state root in a tree
// that the provider can write.
func StateRootOverlap(err error) bool {
	return prooferr.Explains(providercontract.ErrStateRootOverlap, err)
}

// MissingExecutable names the provider CLI that no PATH entry holds, when its
// absence is the whole error. Every missing CLI has the same cause, so a second
// one is told apart by its name.
func MissingExecutable(err error) (string, bool) {
	var missing *cli.NotFoundError
	if !errors.As(err, &missing) || !prooferr.Explains(missing, err) {
		return "", false
	}
	if prooferr.AnyErrorNode(err, func(node error) bool {
		var other *cli.NotFoundError
		return errors.As(node, &other) && other.Name != missing.Name
	}) {
		return "", false
	}
	return missing.Name, true
}
