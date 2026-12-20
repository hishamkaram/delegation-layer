package commandclass

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func TestCommandAcknowledgmentAcceptsOnlyNormalCompletedRefusal(t *testing.T) {
	executable := testsupport.FiniteExecutable(t, "exit 7")
	result, err := transport.ObserveCommand(context.Background(), transport.StartOwned(exec.Command(executable)), time.Second)
	if err == nil {
		t.Fatal("nonzero fake command unexpectedly succeeded")
	}
	acknowledged := Acknowledgment(result, err)
	if acknowledged == nil || *acknowledged {
		t.Fatalf("normal nonzero command was not classified as refusal: %+v %v", result, err)
	}
	if acknowledged = Acknowledgment(transport.CommandResult{Started: true, ExitCode: 0}, errors.New("wait infrastructure failure")); acknowledged != nil {
		t.Fatalf("wait infrastructure failure was classified as acknowledgment: %v", *acknowledged)
	}
}
