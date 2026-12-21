package birth

import (
	"errors"
	"testing"

	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/originfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/restartfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func TestRuntimeRestartPurposeAndBirthRejectOwnerProvenance(t *testing.T) {
	from := restartfixture.Reference().Startup
	initial := infrastartup.InitialOperation{Kind: infrastartup.InitialRuntimeRestart, RestartFrom: from}
	if err := initial.Validate(originfixture.OriginTestRootID); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []infrastartup.InitialOperation{{Kind: infrastartup.InitialRuntimeRestart}, {Kind: infrastartup.InitialEnsureOwn, RestartFrom: from}, {Kind: infrastartup.InitialRuntimeRestart, RestartFrom: from, Source: infrabinding.SavedBindingSource{RootID: originfixture.OriginTestRootID}}} {
		if err := invalid.Validate(originfixture.OriginTestRootID); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("mixed/empty purpose accepted: %+v %v", invalid, err)
		}
	}
	intent := startupfixture.StartupIntentFixture(t)
	intent.Inputs.Initial, intent.Inputs.RuntimeProducer = initial, infrastartup.ProducerOutside
	if err := intent.Inputs.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := ValidateEntry(intent, []string{}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []infrastartup.ProducerKind{"", infrastartup.ProducerResident} {
		intent.Inputs.RuntimeProducer = kind
		if err := intent.Inputs.Validate(); !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("non-outside accepted into startup: kind=%q err=%v", kind, err)
		}
		if err := ValidateEntry(intent, []string{}); !errors.Is(err, infraprotocol.ErrOwnerRequest) {
			t.Fatalf("resident consumption accepted non-outside birth: %v", err)
		}
	}
	intent.Inputs.RuntimeProducer = infrastartup.ProducerOutside
	if err := ValidateEntry(intent, []string{infraorigin.OriginEnvironment + "=untrusted"}); !errors.Is(err, infraprotocol.ErrOwnerRequest) {
		t.Fatalf("inherited origin was treated as outside: %v", err)
	}
}
