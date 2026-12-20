package metarecord

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
)

func TestMetaRecordAcceptsExplicitUnlimitedAndRejectsOmittedBudget(t *testing.T) {
	unlimited := fixtureMeta(t)
	unlimited.RequestedConfig.Budget = policy.UnlimitedBudget
	unlimited.RequestedConfig.NativeTimeout = "1000h0m0s"
	if err := ValidateMetaRecord(&unlimited); err != nil {
		t.Fatalf("unlimited meta rejected: %v", err)
	}
	omitted := fixtureMeta(t)
	omitted.RequestedConfig.Budget = ""
	if err := ValidateMetaRecord(&omitted); !errors.Is(err, policy.ErrBudgetRequired) {
		t.Fatalf("meta without budget error = %v, want ErrBudgetRequired", err)
	}
}
