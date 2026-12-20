package guisession

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relay"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relayfixture"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// The omitted initial operation travels as ensure-own, which the owner
// normalizes back to the omitted value; every other operation is unchanged.
func TestRequestWireRoundTripKeepsInitialOperation(t *testing.T) {
	restart := infrastartup.InitialOperation{Kind: infrastartup.InitialRuntimeRestart, RestartFrom: relayfixture.Owner().Owner}
	for name, tc := range map[string]struct {
		initial, want infrastartup.InitialOperation
	}{
		"omitted": {infrastartup.InitialOperation{}, infrastartup.InitialOperation{Kind: infrastartup.InitialEnsureOwn}},
		"migrate": {infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}, infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}},
		"restart": {restart, restart},
	} {
		t.Run(name, func(t *testing.T) {
			p := Params{Root: "/state", RootID: relayfixture.RootID, UID: 501, Context: relayfixture.Context(), Initial: tc.initial, Deadline: time.Unix(1700000000, 5).UTC()}
			data, err := controlrecord.MarshalCanonical(p.request("boot"))
			if err != nil {
				t.Fatal(err)
			}
			var decoded relay.Request
			if err = controlrecord.DecodeStrict(data, &decoded); err != nil {
				t.Fatal(err)
			}
			if err = decoded.Validate(); err != nil {
				t.Fatal(err)
			}
			if decoded.Initial != tc.want || !decoded.Deadline().Equal(p.Deadline) || decoded.Context != relayfixture.Context() {
				t.Fatalf("decoded %+v", decoded)
			}
		})
	}
}
