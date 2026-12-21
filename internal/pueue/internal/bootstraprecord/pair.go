package bootstraprecord

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// The bootstrap journal owns restart intent, not active identity. Only
// readiness-gated publication may promote Target to the active generation.
type PairRestartIntent struct {
	Predecessor supervisorref.SupervisorRef `json:"predecessor"`
	Target      supervisorref.SupervisorRef `json:"target"`
}

func ValidatePairRestart(root string, intent PairRestartIntent) error {
	for _, binding := range []supervisorref.SupervisorRef{intent.Predecessor, intent.Target} {
		if err := generationref.Validate(binding); err != nil {
			return err
		}
		if !supervisorroot.IsPrivateConfig(root, binding.ConfigPath) {
			return protocol.ErrBinding
		}
	}
	before := intent.Predecessor
	before.ClientExecutable, before.DaemonExecutable = intent.Target.ClientExecutable, intent.Target.DaemonExecutable
	if before != intent.Target || intent.Predecessor == intent.Target {
		return protocol.ErrBinding
	}
	return nil
}
