package restartrequest

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/restartfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func TestRuntimeRestartRequestRequiresCurrentOrOutsideRecoveryPurpose(t *testing.T) {
	intent := startupfixture.StartupIntentFixture(t)
	current, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	request := ownerframe.OwnerRequest{Action: ownerframe.OwnerRuntimeRestart, RestartFrom: current}
	if err = Validate(intent, request); err != nil {
		t.Fatalf("current startup was refused: %v", err)
	}
	request.RestartFrom = restartfixture.Reference().Startup
	if err = Validate(intent, request); !errors.Is(err, infraprotocol.ErrOwnerRequest) {
		t.Fatalf("unbound predecessor was accepted: %v", err)
	}
	intent.Inputs.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialRuntimeRestart, RestartFrom: request.RestartFrom}
	intent.Inputs.RuntimeProducer = infrastartup.ProducerOutside
	startupfixture.RefreshIntentDigest(t, &intent)
	if err = Validate(intent, request); err != nil {
		t.Fatalf("accepted outside recovery purpose was refused: %v", err)
	}
	request.RestartFrom.Epoch = strings.Repeat("f", 32)
	if err = Validate(intent, request); !errors.Is(err, infraprotocol.ErrOwnerRequest) {
		t.Fatalf("recovery changed its original subject: %v", err)
	}
}
