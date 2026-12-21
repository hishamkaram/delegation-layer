package remote

import (
	"context"
	"errors"
	"testing"

	peercheck "github.com/hishamkaram/delegation-layer/internal/remote/capability"
	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
)

func TestPassiveCapabilityRequiresVerifiedPeerAndAllowsStoppedResident(t *testing.T) {
	for _, tc := range []struct {
		name       string
		capability bool
		foreign    bool
		want       error
	}{
		{name: "supported with stopped resident", capability: true},
		{name: "legacy peer", want: peercheck.ErrCapabilityUnsupported},
		{name: "foreign peer", capability: true, foreign: true, want: protocol.ErrIdentity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			coordinator := Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
				calls++
				if request.Operation != protocol.Hello {
					t.Fatalf("capability observation sent %s", request.Operation)
				}
				response := remotetest.ResponseFor(request)
				response.Failure = &protocol.Failure{Code: "resident_not_ready", Message: "stopped"}
				if tc.capability {
					response.Capabilities = []string{protocol.LogsCapability}
				}
				if tc.foreign {
					response.Identity.RootID = "dddddddddddddddddddddddddddddddd"
				}
				return response, nil
			})}
			err := peercheck.Require(t.Context(), coordinator, remotetest.BriefIntent().Destination, protocol.LogsCapability)
			if !errors.Is(err, tc.want) || calls != 1 {
				t.Fatalf("capability error=%v calls=%d, want %v and one Hello", err, calls, tc.want)
			}
		})
	}
}
