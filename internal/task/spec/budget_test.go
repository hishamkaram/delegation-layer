package spec_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/internal/specfixture"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/testsupport/budgetwire"
)

// The expected bytes below are written by hand from the record contracts.
// Finite records must keep the bytes earlier releases wrote; unlimited records
// add only an omitted-when-false marker and carry no deadline.
const (
	finiteTaskJSON = `{"schema_version":1,"root_id":"` + budgetwire.Root + `","task_id":"` + budgetwire.Task +
		`","provider":"fixture:test","mode":"read-only","canonical_cwd":"/fixture/workspace",` +
		`"requested_config":{"permission":"read-only","budget":"1s"},"budget_nanos":1000000000,` +
		`"brief_sha256":"29a8825bd242f14386ee528d76e0e8f1e38f3c8c4047d7b2d6df7493368a17d0","brief_length":5}` + "\n"
)

func TestFiniteTaskRecordKeepsCanonicalBytesAndBudget(t *testing.T) {
	record := specfixture.New(t)
	budgetwire.AssertCanonicalBytes(t, record, finiteTaskJSON)
	budget, err := record.ExecutionBudget()
	if duration, finite := budget.Finite(); err != nil || !finite || duration != time.Second {
		t.Fatalf("finite task budget = %v, %v", budget, err)
	}
}

func TestUnlimitedTaskRequestNormalizesWithoutDeadlineOrTimeoutBound(t *testing.T) {
	record := specfixture.New(t)
	record.RequestedConfig.Budget = policy.UnlimitedBudget
	record.RequestedConfig.NativeTimeout = "60000m"
	record.BudgetNanos = 0
	if err := taskspec.NormalizeRequestedConfig(&record); err != nil {
		t.Fatal(err)
	}
	if record.RequestedConfig.Budget != "unlimited" || record.BudgetNanos != 0 || record.RequestedConfig.NativeTimeout != "1000h0m0s" {
		t.Fatalf("unlimited request normalized to %+v", record)
	}
	if err := taskspec.ValidateTaskRecord(&record); err != nil {
		t.Fatalf("normalized unlimited task rejected: %v", err)
	}
	if budget, err := record.ExecutionBudget(); err != nil || budget != policy.UnlimitedExecutionBudget() {
		t.Fatalf("unlimited task budget = %v, %v", budget, err)
	}
	encoded, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(encoded, []byte(`"budget":"unlimited","native_timeout":"1000h0m0s"},"budget_nanos":0,`)) {
		t.Fatalf("unlimited task bytes = %s", encoded)
	}
	finite := specfixture.New(t)
	if taskspec.CompareRequests(&record, &finite) {
		t.Fatal("unlimited and finite requests compared equal")
	}
}

func TestUnlimitedTaskRejectsNanosProjectionMismatch(t *testing.T) {
	request := specfixture.New(t)
	request.RequestedConfig.Budget = policy.UnlimitedBudget
	request.BudgetNanos = 1
	before := request
	if err := taskspec.NormalizeRequestedConfig(&request); err == nil || err.Error() != "requested budget does not match budget_nanos" {
		t.Fatalf("unlimited request with nanos error = %v", err)
	}
	if !taskspec.CompareRequests(&request, &before) {
		t.Fatal("failed normalization altered the request")
	}
	if err := taskspec.ValidateTaskRecord(&request); err == nil {
		t.Fatal("saved unlimited task with budget_nanos accepted")
	}
	if _, err := request.ExecutionBudget(); err == nil {
		t.Fatal("inconsistent unlimited projection decoded")
	}
	finiteZero := specfixture.New(t)
	finiteZero.BudgetNanos = 0
	if err := taskspec.ValidateTaskRecord(&finiteZero); err == nil {
		t.Fatal("finite task without its nanosecond projection accepted")
	}
}
