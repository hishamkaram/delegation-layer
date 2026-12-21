package stopupdate

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	stopfacts "github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/testsupport/stopfault"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/storefixture"
)

// An ended row owes an observation to each of its stop requests. When one
// observation's proof fails, status stops writing, reports neither the row
// ended nor the visible unproven observation, and returns the uncertainty;
// once the proof succeeds a retry records them all and reports the row ended.
func TestStatusStopsReportNoUnprovenObservation(t *testing.T) {
	store := storefixture.NewStore(t)
	td, _ := testsupport.NewAppTaskInStore(t, store, strings.Repeat("c", 32), false, nil)
	budgetfixture.PrepareAppBudgetRecords(t, td)
	requestAcknowledgedStops(t, td, strings.Repeat("f", 32))
	ended := queueobservation.Observation{Matched: true, State: queueprotocol.StateEnded, NumericTaskID: 7}
	fault := stopfault.New(filepath.Join(td.Dir, "stop"))
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	var response projected.Observation
	err := UpdateStatusStops(t.Context(), td, &response, ended)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Refused() != 1 || response.Liveness == task.LivenessEnded || response.StopsRead {
		t.Fatalf("status over an unproven stop observation = liveness %v stops read %t, %v after %d refused proofs; want the uncertainty and no ended report", response.Liveness, response.StopsRead, err, fault.Refused())
	}
	store.SetFaultInjector(nil)
	response = projected.Observation{}
	if err = UpdateStatusStops(t.Context(), td, &response, ended); err != nil || response.Liveness != task.LivenessEnded || !response.StopsRead || len(response.Stops) != 2 {
		t.Fatalf("status over proven stop observations = %+v, %v; want the row ended and both stops", response, err)
	}
	for _, record := range response.Stops {
		if record.Observation == nil || !record.Observation.Terminated {
			t.Fatalf("stop %+v has no terminated observation after the retry", record)
		}
	}
}

// requestAcknowledgedStops stores a budget stop and a user stop with the
// given ID, each with an acknowledged kill reply for row 7.
func requestAcknowledgedStops(t *testing.T, td *taskdir.TaskDir, userStop string) {
	t.Helper()
	for _, request := range []struct {
		id, cause string
		deadline  time.Time
	}{{"budget", "budget", time.Now().Add(time.Minute)}, {userStop, "user", time.Time{}}} {
		permit, err := td.PrepareStop(request.id, request.cause, request.deadline)
		if err != nil {
			t.Fatal(err)
		}
		if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
			t.Fatal(err)
		}
		if err = td.RecordStopReplyContext(t.Context(), request.id, stopfacts.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true}); err != nil {
			t.Fatal(err)
		}
	}
}
