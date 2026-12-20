package observation

import (
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionpoll"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
)

type inspectionAwaitState struct {
	identity queueprotocol.InspectionIdentity
	polls    inspectionpoll.Schedule
	// reportStageCleanup receives a stage cleanup fault an observation error
	// carried when a durable reread replaces that error.
	reportStageCleanup func(error)
}

type completedInspectionAcceptance struct {
	facts json.RawMessage
	ended bool
}

type completedInspectionObservationResult struct {
	facts         json.RawMessage
	acceptedEnded bool
	pending       *pueue.Pending
	completed     *queueobservation.InspectionObservation
	wait          bool
}

type completedInspectionObservationState struct {
	pending   *pueue.Pending
	completed *queueobservation.InspectionObservation
}

type completedInspectionObservationStep struct {
	facts json.RawMessage
	done  bool
	wait  bool
}
