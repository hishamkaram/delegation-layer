package supervisorreadiness

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func TestHistoricalSupervisorStatusDoesNotReclassifyObservationErrors(t *testing.T) {
	for _, cause := range []error{queueprotocol.ErrBinding, pueue.ErrPrivateEndpointRefused, commandstatus.ErrStatusOperational, context.Canceled, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			result, code, resultErr := Unavailable(supervisorview.New("status"), false, true, cause)
			if code == 0 || resultErr == nil || result.SupervisorControl.ReasonCode != "" || errors.Is(resultErr, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
				t.Fatalf("operational observation became a clean historical refusal: %+v: %v", result.SupervisorControl, resultErr)
			}
		})
	}
}
