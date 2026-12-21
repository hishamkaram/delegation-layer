package commandstatus

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"syscall"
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

func TestStatusCaptureFaultCannotBeTransient(t *testing.T) {
	combined := errors.Join(syscall.EAGAIN, syscall.EIO)
	err := ObservationError(combined)
	if errors.Is(err, ErrStatusTransient) {
		t.Errorf("temporary resource pressure masked a read fault: %v", err)
	}
	if !errors.Is(err, ErrStatusOperational) || !errors.Is(err, combined) {
		t.Errorf("status classification lost the original failure: %v", err)
	}
}

func TestTransientOnlyRequiresOneQualifiedObservation(t *testing.T) {
	status := ObservationError(syscall.EAGAIN)
	observation := errors.Join(protocol.ErrUnknown, status)
	if !TransientOnly(status) || !TransientOnly(fmt.Errorf("status: %w", observation)) {
		t.Fatal("lost the completed transient status")
	}
	for name, err := range map[string]error{
		"marker alone":        ErrStatusTransient,
		"duplicate command":   errors.Join(status, status),
		"another observation": errors.Join(observation, protocol.ErrUnknown),
		"outside EOF":         errors.Join(observation, io.EOF),
		"output limit":        errors.Join(status, protocol.ErrControlLimit),
	} {
		if TransientOnly(err) {
			t.Errorf("%s authorized retry", name)
		}
	}
}
