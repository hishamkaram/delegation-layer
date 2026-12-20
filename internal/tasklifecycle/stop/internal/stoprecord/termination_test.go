package stoprecord

import (
	"errors"
	"testing"
	"time"

	admissionlifetimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	stopfacts "github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/lifetimefixture"
)

func TestRecordStoppedTaskTerminationRequiresNativeLifetimeProof(t *testing.T) {
	const requestID = "cccccccccccccccccccccccccccccccc"
	for _, tc := range []struct {
		name             string
		registerLifetime bool
		wantTerminated   bool
		wantUnverifiable bool
		wantObservation  bool
	}{
		{
			name:            "historical task without lifetime registration",
			wantTerminated:  true,
			wantObservation: true,
		},
		{
			name:             "registered cooperative scope without launch identity",
			registerLifetime: true,
			wantUnverifiable: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
			defer lifecyclefixture.CloseAppTestTask(t, store, td)
			budgetfixture.PrepareAppBudgetRecords(t, td)
			if tc.registerLifetime {
				lifetimefixture.RecordRecoverableLifetime(t, td, admissionlifetimefixture.CurrentBootID(t))
			}
			prepareTerminationStopRecord(t, td, requestID)

			id := int64(7)
			terminated, err := RecordTermination(t.Context(), td, requestID, pueue.StopResult{
				Matched:       true,
				ObservedState: queueprotocol.StateEnded,
				NumericTaskID: &id,
			})
			if terminated != tc.wantTerminated {
				t.Fatalf("terminated = %t, want %t", terminated, tc.wantTerminated)
			}
			if tc.wantUnverifiable != errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
				t.Fatalf("error = %v, want unverifiable=%t", err, tc.wantUnverifiable)
			}

			records, readErr := td.ReadStopRecords()
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(records) != 1 {
				t.Fatalf("stop records = %d, want 1", len(records))
			}
			observed := records[0].Observation != nil && records[0].Observation.Terminated
			if observed != tc.wantObservation {
				t.Fatalf("termination observation = %t, want %t: %+v", observed, tc.wantObservation, records[0])
			}
		})
	}
}

func prepareTerminationStopRecord(t *testing.T, td *taskdir.TaskDir, requestID string) {
	t.Helper()
	permit, err := td.PrepareStop(requestID, "user", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStopReplyContext(t.Context(), requestID, stopfacts.StopReplyFacts{
		NumericTaskID: 7,
		Action:        "kill",
		Acknowledged:  true,
	}); err != nil {
		t.Fatal(err)
	}
}
