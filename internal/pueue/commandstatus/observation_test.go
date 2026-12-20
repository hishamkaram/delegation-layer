package commandstatus

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func TestStatusObservationErrorMarksOnlyTransientCommandFailures(t *testing.T) {
	executable := testsupport.FiniteExecutable(t, "exit 23")
	_, exitErr := transport.ObserveCommand(context.Background(), transport.StartOwned(exec.Command(executable)), time.Second)
	if classified := ObservationError(exitErr); !errors.Is(classified, ErrStatusOperational) || !errors.Is(classified, ErrStatusTransient) {
		t.Fatalf("nonzero status was not transient: %v", classified)
	}
	malformed := errors.Join(protocol.ErrUnknown, errors.New("invalid status schema"))
	if classified := ObservationError(malformed); !errors.Is(classified, ErrStatusOperational) || errors.Is(classified, ErrStatusTransient) {
		t.Fatalf("malformed status became transient: %v", classified)
	}
	limited := errors.Join(exitErr, protocol.ErrControlLimit)
	if classified := ObservationError(limited); errors.Is(classified, ErrStatusTransient) {
		t.Fatalf("status output limit became transient: %v", classified)
	}
}
