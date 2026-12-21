package stoprecord

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/task/testsupport/budgetwire"
)

const (
	budgetFixtureStop = "33333333333333333333333333333333"

	stopSupervisorJSON = `{"client_executable":"/fixture/pueue","client_sha256":"` + "5555555555555555555555555555555555555555555555555555555555555555" +
		`","resolved_config_sha256":"` + "6666666666666666666666666666666666666666666666666666666666666666" +
		`","endpoint":"fixture://supervisor","config_path":"/fixture/supervisor.json","config_digest":"` +
		"7777777777777777777777777777777777777777777777777777777777777777" + `","observed_version":"fixture-v1"}`
	finiteUserStopJSON = `{"meta_sha256":"` + budgetwire.Meta + `","label":"delegate:` + budgetwire.Root + ":" + budgetwire.Task +
		`","budget_nanos":60000000000,"schema_version":1,"root_id":"` + budgetwire.Root + `","task_id":"` + budgetwire.Task +
		`","spec_sha256":"` + budgetwire.Spec + `","request_id":"` + budgetFixtureStop +
		`","cause":"user","supervisor":` + stopSupervisorJSON + `,"requested_at":"2026-10-11T11:00:00Z"}` + "\n"
	unlimitedUserStopJSON = `{"meta_sha256":"` + budgetwire.Meta + `","label":"delegate:` + budgetwire.Root + ":" + budgetwire.Task +
		`","budget_unlimited":true,"schema_version":1,"root_id":"` + budgetwire.Root + `","task_id":"` + budgetwire.Task +
		`","spec_sha256":"` + budgetwire.Spec + `","request_id":"` + budgetFixtureStop +
		`","cause":"user","supervisor":` + stopSupervisorJSON + `,"requested_at":"2026-10-11T11:00:00Z"}` + "\n"
)

func TestStopRequestBudgetRepresentation(t *testing.T) {
	finite := decodeStopRequest(t, finiteUserStopJSON)
	if budget, err := finite.ExecutionBudget(); err != nil || budget.Nanos() != int64(time.Minute) {
		t.Fatalf("finite stop budget = %v, %v", budget, err)
	}
	unlimited := decodeStopRequest(t, unlimitedUserStopJSON)
	if budget, err := unlimited.ExecutionBudget(); err != nil || !budget.Unlimited() {
		t.Fatalf("unlimited stop budget = %v, %v", budget, err)
	}

	silence := unlimited
	silence.RequestID, silence.Cause, silence.Deadline = silencepolicy.StopCauseOutputSilence, silencepolicy.StopCauseOutputSilence, "2026-10-11T12:00:00Z"
	if err := ValidateStopRequestRecord(&silence); err != nil {
		t.Fatalf("output-silence stop for unlimited budget rejected: %v", err)
	}
	finiteBudgetStop := finite
	finiteBudgetStop.RequestID, finiteBudgetStop.Cause, finiteBudgetStop.Deadline = "budget", "budget", "2026-10-11T12:00:00Z"
	if err := ValidateStopRequestRecord(&finiteBudgetStop); err != nil {
		t.Fatalf("finite budget stop rejected: %v", err)
	}
	unlimitedBudgetStop := finiteBudgetStop
	unlimitedBudgetStop.BudgetNanos, unlimitedBudgetStop.BudgetUnlimited = 0, true
	if err := ValidateStopRequestRecord(&unlimitedBudgetStop); !errors.Is(err, recordfault.ErrIdentityMismatch) {
		t.Fatalf("budget stop for an unlimited budget error = %v, want ErrIdentityMismatch", err)
	}
	for name, mutate := range map[string]func(*StopRequestRecord){
		"finite without nanos": func(r *StopRequestRecord) { r.BudgetNanos = 0 },
		"unlimited with nanos": func(r *StopRequestRecord) { r.BudgetUnlimited = true },
	} {
		record := finite
		mutate(&record)
		if err := ValidateStopRequestRecord(&record); !errors.Is(err, recordfault.ErrIdentityMismatch) {
			t.Errorf("%s: error = %v, want ErrIdentityMismatch", name, err)
		}
	}
}

func decodeStopRequest(t *testing.T, data string) StopRequestRecord {
	t.Helper()
	var record StopRequestRecord
	if err := controlrecord.DecodeStrict([]byte(data), &record); err != nil {
		t.Fatal(err)
	}
	if err := ValidateStopRequestRecord(&record); err != nil {
		t.Fatalf("stop request rejected: %v", err)
	}
	budgetwire.AssertCanonicalBytes(t, record, data)
	return record
}
