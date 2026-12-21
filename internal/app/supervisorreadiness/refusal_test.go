package supervisorreadiness

import (
	"errors"
	"testing"

	statusfixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/supervisorfixture"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func TestLegacyStatusReportsRefusedEndpointUnreachable(t *testing.T) {
	refusal := errors.Join(queueprotocol.ErrBinding, pueue.ErrPrivateEndpointRefused)
	result, code, cause, done := Legacy(statusfixture.MigrationResponse(), false, true, false, refusal)
	control := result.SupervisorControl
	if !done || code != 1 || control.LegacyReachability != "unreachable" || control.ActiveWork != "unknown" || control.NextAction != "stop_and_report" {
		t.Fatalf("legacy refused status = done %t code %d %+v", done, code, control)
	}
	if !errors.Is(cause, pueue.ErrPrivateEndpointRefused) || cause.Error() != "private supervisor is unreachable" {
		t.Fatalf("legacy status did not retain its bounded typed cause: %v", cause)
	}
	result, _, cause, _ = Legacy(statusfixture.MigrationResponse(), false, true, false, queueprotocol.ErrBinding)
	if result.SupervisorControl.LegacyReachability != "incompatible" || errors.Is(cause, queueprotocol.ErrBinding) {
		t.Fatalf("unrelated verification failure changed presentation: %+v %v", result.SupervisorControl, cause)
	}
}
