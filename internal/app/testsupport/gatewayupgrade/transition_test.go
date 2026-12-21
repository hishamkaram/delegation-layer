package gatewayupgrade

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
)

func TestRetryPreservesNativeUpgradeSubject(t *testing.T) {
	op := "upgrade-v1:" + strings.Repeat("a", 32)
	empty := gatewayreply.UpgradeObservation{Phase: "supervisor_maintenance_pending"}
	bound := gatewayreply.UpgradeObservation{Phase: "supervisor_transition", Supervisor: nativeupgrade.NativeTransition{OperationID: op, Phase: "draining", Pending: true}}
	mixed := empty
	mixed.Supervisor = bound.Supervisor
	handoff := bound
	handoff.Supervisor.HandoffNeeded = true
	restart := empty
	restart.ServiceRestarted = true
	root := empty
	root.Native.RootContextMatches = true
	verified := empty
	verified.Native.CapabilitiesVerified = true

	for _, tc := range []struct {
		name     string
		progress gatewayreply.UpgradeObservation
		expected string
		retry    bool
	}{
		{"unbound maintenance", empty, "", true},
		{"exact operation", bound, op, true},
		{"lost operation", empty, op, false},
		{"new operation", bound, "", false},
		{"substituted operation", bound, "upgrade-v1:" + strings.Repeat("b", 32), false},
		{"maintenance with operation", mixed, "", false},
		{"handoff and pending", handoff, op, false},
		{"premature restart", restart, "", false},
		{"premature root verification", root, "", false},
		{"premature capabilities", verified, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := gatewayreply.Response{Upgrade: &tc.progress, Failure: "gateway_upgrade_pending", NextAction: "retry_gateway_upgrade_same_profile"}
			if got := gatewayUpgradeNativePending(response, 3, tc.expected); got != tc.retry {
				t.Fatalf("same-profile retry = %t, want %t", got, tc.retry)
			}
			if gatewayUpgradeNativePending(response, 1, tc.expected) {
				t.Error("unexpected retry after non-pending exit")
			}
			response.NextAction = ""
			if gatewayUpgradeNativePending(response, 3, tc.expected) {
				t.Error("unexpected retry without explicit permission")
			}
		})
	}
}
