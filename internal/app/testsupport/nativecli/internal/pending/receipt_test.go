package pending

import (
	"errors"
	"os"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/availability"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
)

func TestRuntimeRestartCLICleanupRefusesUnknownSuccessorBirth(t *testing.T) {
	prior, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	receipt := runtimeRestartCLICleanupReceipt{Phase: restartstate.RuntimeRestartSuccessorAccepted, OldPID: prior.PID(), OldStart: prior.StartToken()}
	if reference, err := receipt.ActiveBirth(); err == nil || reference != (processidentity.ProcessRef{}) {
		t.Fatalf("unknown accepted birth supplied cleanup authority: reference=%+v err=%v", reference, err)
	}
	if availability.Only(errors.Join(syscall.ECONNREFUSED, os.ErrPermission)) {
		t.Fatal("ordinary endpoint unavailability concealed an independent cleanup fault")
	}
}
