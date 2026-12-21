package startrecord

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordbudget"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtime"
)

// ProviderStartRecord is stored in provider.start. A finite budget is a
// positive BudgetNanos with BudgetUnlimited omitted, which keeps the bytes
// written before unlimited budgets existed. An unlimited budget writes
// budget_nanos 0 with budget_unlimited true; readers that require a positive
// budget_nanos or reject unknown fields fail closed on it.
type ProviderStartRecord struct {
	SchemaVersion   int    `json:"schema_version"`
	RootID          string `json:"root_id"`
	TaskID          string `json:"task_id"`
	SpecSHA256      string `json:"spec_sha256"`
	MetaSHA256      string `json:"meta_sha256"`
	BudgetNanos     int64  `json:"budget_nanos"`
	BudgetUnlimited bool   `json:"budget_unlimited,omitempty"`
	CreatedAt       string `json:"created_at"`
}

// ValidateProviderStartRecord validates a provider.start record.
func ValidateProviderStartRecord(r *ProviderStartRecord) error {
	if r == nil {
		return errors.New("nil provider.start record")
	}
	if r.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: provider.start schema %d", recordfault.ErrUnsupportedSchema, r.SchemaVersion)
	}
	if err := recordid.ValidateRootID(r.RootID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(r.TaskID); err != nil {
		return err
	}
	if err := taskdigest.ValidateSHA256(r.SpecSHA256); err != nil {
		return fmt.Errorf("provider.start spec_sha256: %w", err)
	}
	if err := taskdigest.ValidateSHA256(r.MetaSHA256); err != nil {
		return fmt.Errorf("provider.start meta_sha256: %w", err)
	}
	if _, err := r.ExecutionBudget(); err != nil {
		return err
	}
	return recordtime.Validate(r.CreatedAt)
}

// ExecutionBudget decodes the budget bound into provider.start.
func (r *ProviderStartRecord) ExecutionBudget() (policy.ExecutionBudget, error) {
	if r == nil {
		return policy.ExecutionBudget{}, errors.New("nil provider.start record")
	}
	budget, err := recordbudget.Decode(r.BudgetNanos, r.BudgetUnlimited)
	if err != nil {
		return policy.ExecutionBudget{}, fmt.Errorf("provider.start budget: %w", err)
	}
	return budget, nil
}
