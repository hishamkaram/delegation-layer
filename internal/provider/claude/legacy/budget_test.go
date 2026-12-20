package legacy_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/claude"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/legacy"
)

func TestLegacyPolicyRefusesUnlimitedBudget(t *testing.T) {
	legacy.RequireUnlimitedBudgetRefused(t, claude.PrepareSuccessorCandidate)
}
