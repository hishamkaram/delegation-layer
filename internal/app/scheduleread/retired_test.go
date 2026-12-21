package scheduleread_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementtest"
)

func TestScheduleExecutionReportsRetiredTaskAsPruned(t *testing.T) {
	state, td, _, _ := schedulefixture.Execution(t, false)
	retirementtest.Retire(t, state, td)
	record, err := state.ReadTaskRetirementContext(t.Context(), td.TaskID)
	if err != nil || record == nil {
		t.Fatalf("retirement record = %+v, %v", record, err)
	}
	response, code, _ := schedulefixture.Run(t, app.Run, state.Root, "execution", td.TaskID)
	execution := schedulefixture.RequireRead(t, response, code)
	evidence := execution.LocalEvidence
	if evidence.TaskPresence != "pruned" || evidence.Provenance != "retirement_record" || execution.NextAction != "none" || evidence.Publication != task.PublicationUnknown.String() || evidence.Payload != nil ||
		evidence.Closure != (scheduleview.ExecutionClosure{Kind: record.ClosureKind, Closed: true}) {
		t.Fatalf("schedule execution of retired task: code=%d execution=%+v evidence=%+v", code, execution, evidence)
	}
}
