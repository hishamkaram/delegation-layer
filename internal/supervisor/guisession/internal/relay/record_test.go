package relay

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relayfixture"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
)

func TestResultDistinguishesPreEstablishmentFailures(t *testing.T) {
	for code, noWork := range map[string]bool{
		FailureInvalidRequest: true, FailureExpired: true, FailureBootChanged: true, FailureNotGUISession: true, FailureEstablishment: false,
	} {
		published := Result{Version: Version, Failure: code}
		if err := published.Validate(); err != nil || published.StartedNoWork() != noWork {
			t.Fatalf("%s: err %v noWork %t", code, err, published.StartedNoWork())
		}
	}
	owner := relayfixture.Owner()
	for _, invalid := range []Result{
		{Version: Version},
		{Version: Version, Failure: "other"},
		{Version: Version, Failure: FailureExpired, Owner: &owner},
		{Version: Version, Owner: &infrapreparation.EstablishedOwner{}},
	} {
		if invalid.Validate() == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
}
