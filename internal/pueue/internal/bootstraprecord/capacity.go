package bootstraprecord

import (
	"math"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/restartrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Fresh native births are bounded by Linux's uint64 start ticks or Darwin's
// two int64 timestamp fields and uint64 uniqueid. Historical readers retain
// their existing token validity; this bound reserves only a future native birth.
const maxRuntimeRestartBirthTokenBytes = 72

func MarshalRuntimeRestart(record restartrecord.Record) ([]byte, error) {
	data, err := controlrecord.MarshalCanonical(Record{SchemaVersion: task.SchemaVersion, RuntimeRestart: &record})
	if err != nil {
		return nil, err
	}
	if len(data) > protocol.MaxControlBytes {
		return nil, restartstate.RetirementLimit(protocol.ErrControlLimit)
	}
	return data, nil
}

// Reserve the complete future record before destructive shutdown or native
// Start. This copy is capacity data only; its placeholder birth is never
// persisted, observed as a process or used to grant lifecycle authority.
func ReserveBirth(record restartrecord.Record) error {
	reserved := record
	reserved.NewPID = math.MaxInt
	reserved.NewProcessStart = strings.Repeat("9", maxRuntimeRestartBirthTokenBytes)
	_, err := MarshalRuntimeRestart(reserved)
	return err
}
