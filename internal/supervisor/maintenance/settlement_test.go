package maintenance_test

import (
	"errors"
	"os"
	"strings"
	"testing"

	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
)

func TestInspectionPreparationRetainsOnlyExactSettlementBlocker(t *testing.T) {
	settlement := maintenancepolicy.AuxiliaryMaintenancePending("inspection", strings.Repeat("c", 32), "inspection_closure_unproven", "settle_inspection")
	for _, test := range []struct {
		name  string
		cause error
		keep  bool
	}{
		{"eligible settlement", settlement, true},
		{"independent fault", errors.Join(settlement, os.ErrPermission), false},
		{"missing record", errors.Join(settlement, os.ErrNotExist), false},
		{"deadline recovery", maintenancepolicy.AuxiliaryMaintenancePending("inspection", strings.Repeat("c", 32), "recovery_required", "run_supervisor_ensure_owner"), false},
		{"unrelated busy", maintenancepolicy.ErrRuntimeQuiescenceBusy, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if keep := maintenancepolicy.InspectionSettlementPending(test.cause); keep != test.keep {
				t.Fatalf("keep settlement blocker=%t, want %t", keep, test.keep)
			}
		})
	}
}
