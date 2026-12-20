package guirelay_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/guirelay"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// Only a relay that proves no helper ran owner work may fall back to a local
// birth; every other outcome must end the birth with the relay's result.
func TestGUIRelayOutcomeFallsBackOnlyWhenUnavailable(t *testing.T) {
	owner := infrapreparation.EstablishedOwner{Owner: infrastartup.StartupReference{Sequence: 3, Epoch: "e", IntentSHA256: "i"}}
	cases := map[string]struct {
		owner       infrapreparation.EstablishedOwner
		err         error
		wantRelayed bool
	}{
		"helper established":    {owner, nil, true},
		"no helper ran":         {infrapreparation.EstablishedOwner{}, fmt.Errorf("%w: no gui domain", guisession.ErrUnavailable), false},
		"helper may have run":   {infrapreparation.EstablishedOwner{}, fmt.Errorf("%w: %w", guisession.ErrUnresolved, context.DeadlineExceeded), true},
		"helper failed":         {infrapreparation.EstablishedOwner{}, &guisession.EstablishmentFailedError{Reason: infrapreparation.PreparationReasonStateUnreadable}, true},
		"unclassified fault":    {infrapreparation.EstablishedOwner{}, errors.New("relay fault"), true},
		"cancelled after claim": {infrapreparation.EstablishedOwner{}, context.Canceled, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, relayed, err := guirelay.Outcome(tc.owner, tc.err)
			if relayed != tc.wantRelayed {
				t.Fatalf("relayed %t, want %t", relayed, tc.wantRelayed)
			}
			if !relayed && (err != nil || got != (infrapreparation.EstablishedOwner{})) {
				t.Fatalf("local fallback carried owner %+v err %v", got, err)
			}
			if relayed && (!errors.Is(err, tc.err) || got != tc.owner) {
				t.Fatalf("relay outcome changed: owner %+v err %v", got, err)
			}
		})
	}
}
