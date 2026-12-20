package startrecord

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/testsupport/budgetwire"
)

const (
	providerStartPrefixJSON = `{"schema_version":1,"root_id":"` + budgetwire.Root + `","task_id":"` + budgetwire.Task +
		`","spec_sha256":"` + budgetwire.Spec + `","meta_sha256":"` + budgetwire.Meta + `",`
	finiteProviderStartJSON    = providerStartPrefixJSON + `"budget_nanos":60000000000,"created_at":"2026-10-11T11:00:00Z"}` + "\n"
	unlimitedProviderStartJSON = providerStartPrefixJSON + `"budget_nanos":0,"budget_unlimited":true,"created_at":"2026-10-11T11:00:00Z"}` + "\n"
)

func TestProviderStartBudgetRepresentation(t *testing.T) {
	finite := decodeProviderStart(t, finiteProviderStartJSON)
	if budget, err := finite.ExecutionBudget(); err != nil || budget.Nanos() != int64(time.Minute) || budget.Unlimited() {
		t.Fatalf("finite provider.start budget = %v, %v", budget, err)
	}
	unlimited := decodeProviderStart(t, unlimitedProviderStartJSON)
	if budget, err := unlimited.ExecutionBudget(); err != nil || budget != policy.UnlimitedExecutionBudget() {
		t.Fatalf("unlimited provider.start budget = %v, %v", budget, err)
	}
	for name, mutate := range map[string]func(*ProviderStartRecord){
		"finite without nanos":     func(r *ProviderStartRecord) { r.BudgetNanos = 0 },
		"negative nanos":           func(r *ProviderStartRecord) { r.BudgetNanos = -1 },
		"unlimited with nanos":     func(r *ProviderStartRecord) { r.BudgetUnlimited = true },
		"unlimited with negatives": func(r *ProviderStartRecord) { r.BudgetUnlimited, r.BudgetNanos = true, -1 },
	} {
		record := finite
		mutate(&record)
		if err := ValidateProviderStartRecord(&record); err == nil {
			t.Errorf("%s: invalid provider.start budget accepted", name)
		}
	}
}

// releasedProviderStartRecord is the provider.start shape before unlimited
// budgets. Its strict decoder must reject the unlimited marker rather than
// read budget_nanos 0 as a budget.
type releasedProviderStartRecord struct {
	SchemaVersion int    `json:"schema_version"`
	RootID        string `json:"root_id"`
	TaskID        string `json:"task_id"`
	SpecSHA256    string `json:"spec_sha256"`
	MetaSHA256    string `json:"meta_sha256"`
	BudgetNanos   int64  `json:"budget_nanos"`
	CreatedAt     string `json:"created_at"`
}

func TestReleasedProviderStartReaderFailsClosedOnUnlimited(t *testing.T) {
	var released releasedProviderStartRecord
	if err := controlrecord.DecodeStrict([]byte(finiteProviderStartJSON), &released); err != nil {
		t.Fatalf("released reader rejected finite bytes: %v", err)
	}
	released = releasedProviderStartRecord{}
	if err := controlrecord.DecodeStrict([]byte(unlimitedProviderStartJSON), &released); err == nil {
		t.Fatalf("released reader accepted unlimited provider.start as %+v", released)
	}
}

func decodeProviderStart(t *testing.T, data string) ProviderStartRecord {
	t.Helper()
	var record ProviderStartRecord
	if err := controlrecord.DecodeStrict([]byte(data), &record); err != nil {
		t.Fatal(err)
	}
	if err := ValidateProviderStartRecord(&record); err != nil {
		t.Fatalf("provider.start rejected: %v", err)
	}
	budgetwire.AssertCanonicalBytes(t, record, data)
	return record
}
