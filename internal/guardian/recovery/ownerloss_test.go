package recovery

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

// The loss is named only when it is everything that recovery met.
func TestALostGuardianIsNamedOnlyForTheWholeError(t *testing.T) {
	launch, err := launchidentity.NewLaunchRef(1, "token", 1)
	if err != nil {
		t.Fatal(err)
	}
	unproven := fmt.Errorf("%w: owner is not bound", scopeerr.ErrUnverifiableLaunch)
	recovered := func(assurance string, terminate error, refs ...launchidentity.LaunchRef) error {
		return recoverLifetimeScope(t.Context(), &cleanupProbe{emptyResults: []bool{false, false}, terminateErr: terminate}, refs, assurance)
	}
	const cooperative, exact = lifetimerecord.LifetimeAssuranceCooperative, lifetimerecord.LifetimeAssuranceExact
	for name, test := range map[string]struct {
		err   error
		named bool
	}{
		"no launch":                  {recovered(cooperative, nil), true},
		"launch ended":               {recovered(cooperative, nil, launch), true},
		"launch out of reach":        {recovered(cooperative, unproven, launch), true},
		"failed signal":              {recovered(cooperative, errors.Join(unproven, errors.New("signal")), launch), false},
		"worker that did not end":    {errors.Join(recovered(cooperative, unproven, launch), errors.New("wait")), false},
		"exact scope, same identity": {recovered(exact, unproven, launch), false},
		"no error":                   {nil, false},
	} {
		named := nameOwnerLoss("id", test.err)
		var fact *controlfact.ControlFactError
		if errors.As(named, &fact) != test.named {
			t.Errorf("%s: %v", name, named)
		}
		if test.named && (fact.ReasonCode != OwnerLost || fact.NextAction != "stop_and_report" || !strings.Contains(fact.Error(), "restart") || !errors.Is(named, scopeerr.ErrUnverifiableLaunch)) {
			t.Errorf("%s: %+v", name, fact)
		}
	}
}
