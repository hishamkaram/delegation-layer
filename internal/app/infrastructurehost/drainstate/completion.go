package drainstate

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/cleanupclaim"

	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Incomplete(cause error) bool {
	var pending *upgradestate.PrivateUpgradeError
	if !errors.As(cause, &pending) || pending.ReasonCode != "drain_incomplete" || taskdir.CleanupFault(cause) || cleanupclaim.Retained(cause) {
		return false
	}
	if prooferr.AnyErrorNode(cause, func(node error) bool {
		var other *upgradestate.PrivateUpgradeError
		return errors.As(node, &other) && other.ReasonCode != "drain_incomplete"
	}) {
		return false
	}
	return prooferr.AllErrorCauses(cause, func(leaf error) bool { return errors.Is(leaf, upgradestate.ErrPrivateUpgradePending) })
}
