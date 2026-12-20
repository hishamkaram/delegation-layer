package contract

import (
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/testsupport/contractfixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/testsupport/selectionfixture"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
)

func testDefinition() Definition {
	return Definition{
		DefinitionHeader: DefinitionHeader{
			ScheduleID: contractfixture.ScheduleID,
			CreatedAt:  contractfixture.At(1_000),
			Cron:       "0 9 * * 1-5",
			Timezone:   "Europe/Berlin",
			Request:    selectionfixture.Legacy(),
		},
		Brief: []byte("summarize open issues"),
	}
}

func testOccurrence() scheduleoccurrence.Occurrence {
	return scheduleoccurrence.Occurrence{TaskID: contractfixture.TaskID, ScheduleID: contractfixture.ScheduleID, Due: contractfixture.At(2_000), ArmedAt: contractfixture.At(2_001)}
}
