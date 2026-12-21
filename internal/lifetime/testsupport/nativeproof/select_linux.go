//go:build linux

package nativeproof

import (
	"testing"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/proofreceipt"
)

func Exercise(t *testing.T, plan lifetimeplan.Plan, receipt *proofreceipt.Receipt) proofreceipt.Observation {
	t.Helper()
	if !proofreceipt.Expected(plan) {
		t.Fatalf("Linux Prepare selected unsupported backend %s/%s", plan.Kind(), plan.Assurance())
	}
	switch plan.Kind() {
	case lifetimebackend.KindCgroupV2:
		return exerciseLinuxNativeCgroupContainment(t, plan, receipt)
	case lifetimebackend.KindProcessGroup:
		return exerciseNativeProcessGroup(t, plan, "Linux private session with owner-bound process termination", receipt)
	default:
		t.Fatalf("Linux Prepare selected unknown backend %q", plan.Kind())
		return proofreceipt.Observation{}
	}
}
