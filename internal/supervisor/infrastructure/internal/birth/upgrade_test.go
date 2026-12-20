package birth

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func TestUpgradePreflightBirthRequiresOutsideProducer(t *testing.T) {
	initial := infrastartup.InitialOperation{Kind: infrastartup.InitialUpgradePreflight}
	for _, producer := range []infrastartup.ProducerKind{infrastartup.ProducerOutside, infrastartup.ProducerResident} {
		err := ValidateProducer(initial, producer)
		if producer == infrastartup.ProducerOutside && err != nil || producer != infrastartup.ProducerOutside && err == nil {
			t.Fatalf("producer eligibility mismatch: %s %v", producer, err)
		}
	}
	intent := startupfixture.StartupIntentFixture(t)
	intent.Inputs.Initial = initial
	if err := intent.Inputs.Validate(); err == nil {
		t.Fatal("preflight startup omitted producer provenance")
	}
	intent.Inputs.RuntimeProducer = infrastartup.ProducerOutside
	if err := intent.Inputs.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := ValidateEntry(intent, nil); err != nil {
		t.Fatal(err)
	}
	origin, err := infraorigin.NewOrigin(intent.Inputs.Root, intent.Inputs.RootID)
	if err != nil {
		t.Fatal(err)
	}
	environment, err := infraorigin.WithOrigin(nil, origin)
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateEntry(intent, environment); err == nil {
		t.Fatal("preflight birth accepted a resident/provider origin")
	}
}
