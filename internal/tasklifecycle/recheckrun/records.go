package recheckrun

import (
	"github.com/hishamkaram/delegation-layer/internal/taskdir/assessment"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

type RecheckStage uint8

const (
	RecheckInspection RecheckStage = iota
	RecheckEligibility
	RecheckInterpreter
	RecheckAssessment
)

// Reassessment preserves the original publication beside its separate offline
// assessment. Stage identifies where an error occurred, without CLI codes.
type Reassessment struct {
	Inspection *taskfacts.TaskInspection
	Assessment *assessment.Result
	Stage      RecheckStage
}
