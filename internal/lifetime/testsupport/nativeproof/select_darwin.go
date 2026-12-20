//go:build darwin

package nativeproof

import (
	"testing"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/proofreceipt"
)

func Exercise(t *testing.T, plan lifetimeplan.Plan, receipt *proofreceipt.Receipt) proofreceipt.Observation {
	t.Helper()
	if plan.Kind() != lifetimebackend.KindProcessGroup || plan.Assurance() != lifetimebackend.AssuranceCooperative {
		t.Fatalf("Darwin Prepare selected unsupported backend %s/%s", plan.Kind(), plan.Assurance())
	}
	return exerciseNativeProcessGroup(t, plan, "Darwin private session with process identity-checked termination", receipt)
}
