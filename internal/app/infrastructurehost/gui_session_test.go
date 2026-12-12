package infrastructurehost

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
)

// Only a relay that proves no helper ran owner work may fall back to a local
// birth; every other outcome must end the birth with the relay's result.
func TestGUIRelayOutcomeFallsBackOnlyWhenUnavailable(t *testing.T) {
	owner := infrastructure.EstablishedOwner{Owner: infrastructure.StartupReference{Sequence: 3, Epoch: "e", IntentSHA256: "i"}}
	cases := map[string]struct {
		owner       infrastructure.EstablishedOwner
		err         error
		wantRelayed bool
	}{
		"helper established":    {owner, nil, true},
		"no helper ran":         {infrastructure.EstablishedOwner{}, fmt.Errorf("%w: no gui domain", guisession.ErrUnavailable), false},
		"helper may have run":   {infrastructure.EstablishedOwner{}, fmt.Errorf("%w: %w", guisession.ErrUnresolved, context.DeadlineExceeded), true},
		"helper failed":         {infrastructure.EstablishedOwner{}, &guisession.EstablishmentFailedError{Reason: infrastructure.PreparationReasonStateUnreadable}, true},
		"unclassified fault":    {infrastructure.EstablishedOwner{}, errors.New("relay fault"), true},
		"cancelled after claim": {infrastructure.EstablishedOwner{}, context.Canceled, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, relayed, err := guiRelayOutcome(tc.owner, tc.err)
			if relayed != tc.wantRelayed {
				t.Fatalf("relayed %t, want %t", relayed, tc.wantRelayed)
			}
			if !relayed && (err != nil || got != (infrastructure.EstablishedOwner{})) {
				t.Fatalf("local fallback carried owner %+v err %v", got, err)
			}
			if relayed && (!errors.Is(err, tc.err) || got != tc.owner) {
				t.Fatalf("relay outcome changed: owner %+v err %v", got, err)
			}
		})
	}
}
