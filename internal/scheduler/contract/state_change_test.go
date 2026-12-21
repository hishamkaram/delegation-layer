package contract

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/testsupport/contractfixture"
)

func TestValidateStateChangeAllowsOnlyLiveTransitions(t *testing.T) {
	states := []State{StateEnabled, StatePaused, StateDeleted}
	permitted := map[[2]State]bool{
		{StateEnabled, StatePaused}:  true,
		{StateEnabled, StateDeleted}: true,
		{StatePaused, StateEnabled}:  true,
		{StatePaused, StateDeleted}:  true,
	}
	for _, from := range states {
		for _, to := range states {
			err := ValidateStateChange(StateChange{ScheduleID: contractfixture.ScheduleID, From: from, To: to})
			if (err == nil) != permitted[[2]State{from, to}] {
				t.Errorf("%s -> %s: err=%v, want permitted=%v", from, to, err, permitted[[2]State{from, to}])
			}
		}
	}
	for _, change := range []StateChange{
		{ScheduleID: "bad", From: StateEnabled, To: StatePaused},
		{ScheduleID: contractfixture.ScheduleID, From: "archived", To: StatePaused},
		{ScheduleID: contractfixture.ScheduleID, From: StatePaused, To: "running"},
	} {
		if err := ValidateStateChange(change); err == nil {
			t.Errorf("%+v accepted", change)
		}
	}
}

func TestResumeRecordsOnlyAForwardPausedSpan(t *testing.T) {
	valid := Resume{ExpectedCursor: contractfixture.At(100), From: contractfixture.At(100), To: contractfixture.At(200)}
	if span := valid.Span(); span.Reason != SkipPaused || !span.From.Equal(valid.From) || !span.To.Equal(valid.To) {
		t.Fatalf("resume span %+v", span)
	}
	resume := StateChange{ScheduleID: contractfixture.ScheduleID, From: StatePaused, To: StateEnabled, Resume: &valid}
	if err := ValidateStateChange(resume); err != nil {
		t.Fatalf("valid resume rejected: %v", err)
	}
	later := Resume{ExpectedCursor: contractfixture.At(100), From: contractfixture.At(150), To: contractfixture.At(200)}
	if err := ValidateStateChange(StateChange{ScheduleID: contractfixture.ScheduleID, From: StatePaused, To: StateEnabled, Resume: &later}); err != nil {
		t.Fatalf("resume starting after the cursor rejected: %v", err)
	}
	refused := map[string]StateChange{
		"pause with span":    {ScheduleID: contractfixture.ScheduleID, From: StateEnabled, To: StatePaused, Resume: &valid},
		"delete with span":   {ScheduleID: contractfixture.ScheduleID, From: StatePaused, To: StateDeleted, Resume: &valid},
		"resume deleted":     {ScheduleID: contractfixture.ScheduleID, From: StateDeleted, To: StateEnabled, Resume: &valid},
		"empty span":         {ScheduleID: contractfixture.ScheduleID, From: StatePaused, To: StateEnabled, Resume: &Resume{ExpectedCursor: contractfixture.At(100), From: contractfixture.At(200), To: contractfixture.At(200)}},
		"before cursor":      {ScheduleID: contractfixture.ScheduleID, From: StatePaused, To: StateEnabled, Resume: &Resume{ExpectedCursor: contractfixture.At(100), From: contractfixture.At(99), To: contractfixture.At(200)}},
		"local span end":     {ScheduleID: contractfixture.ScheduleID, From: StatePaused, To: StateEnabled, Resume: &Resume{ExpectedCursor: contractfixture.At(100), From: contractfixture.At(100), To: time.Unix(200, 0)}},
		"zero expected time": {ScheduleID: contractfixture.ScheduleID, From: StatePaused, To: StateEnabled, Resume: &Resume{From: contractfixture.At(100), To: contractfixture.At(200)}},
	}
	for name, change := range refused {
		if err := ValidateStateChange(change); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
