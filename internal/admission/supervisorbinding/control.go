package supervisorbinding

import (
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
)

func SupervisorOptionsForCandidate(base pueue.Options, candidate providercandidate.ProfileCandidate) (pueue.Options, error) {
	if base.ObservationTimeout < 0 {
		return pueue.Options{}, queueprotocol.ErrConfiguration
	}
	if candidate.Inspection == nil {
		return base, nil
	}
	definition, _, err := candidate.Inspection.Snapshot()
	if err != nil {
		return pueue.Options{}, err
	}
	return supervisorenv.OptionsWithEnvironment(base, definition.Environment), nil
}
