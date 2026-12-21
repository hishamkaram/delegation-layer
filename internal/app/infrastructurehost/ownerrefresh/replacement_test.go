package ownerrefresh_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownerrefresh"

	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradediagnostic"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
)

func TestUpgradeRefreshRetirementPolicy(t *testing.T) {
	cases := []struct {
		name    string
		stage   upgradediagnostic.MigrationStage
		refresh ownerrefresh.Decision
		retire  bool
		refused bool
	}{
		{"no upgrade explicit", "", ownerrefresh.Explicit, true, false},
		{"no upgrade needed", "", ownerrefresh.Needed, true, false},
		{"keep never retires", "", ownerrefresh.Keep, false, false},
		{"prepared target explicit", "target_prepared", ownerrefresh.Explicit, true, false},
		{"accepted Start explicit", upgradediagnostic.SuccessorStartAccepted, ownerrefresh.Explicit, false, true},
		{"accepted Start needed", upgradediagnostic.SuccessorStartAccepted, ownerrefresh.Needed, false, true},
		{"completion tail explicit keeps Wait holder", upgradediagnostic.CompletionRecorded, ownerrefresh.Explicit, false, false},
		{"completion tail needed helper", upgradediagnostic.CompletionRecorded, ownerrefresh.Needed, true, false},
		{"completion tail keep", upgradediagnostic.CompletionRecorded, ownerrefresh.Keep, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			retire, err := ownerrefresh.Retires(c.stage, c.refresh)
			var pending *upgradestate.PrivateUpgradeError
			refused := errors.Is(err, upgradestate.ErrPrivateUpgradePending) && errors.As(err, &pending) && pending.ReasonCode == ownerrefresh.SuccessorStartAccepted
			if retire != c.retire || refused != c.refused || !c.refused && err != nil {
				t.Fatalf("retire=%t refused=%t err=%v; want retire=%t refused=%t", retire, refused, err, c.retire, c.refused)
			}
		})
	}
}
