package control

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

func TestRetentionRejectsContradictoryOrMisdirectedFallback(t *testing.T) {
	epoch := journal.Epoch{
		Epoch: "0123456789abcdef0123456789abcdef", Protocol: protocol.ProtocolVersion,
		Host: protocol.Identity{PID: 42, StartToken: "original"},
	}
	status := wire.Status{State: "ready", Epoch: epoch.Epoch, Host: epoch.Host, Protocol: epoch.Protocol}
	changed := status
	changed.Host.StartToken = "replacement"
	badTime := status
	badTime.NextRetryAt = "tomorrow"
	for _, tc := range []struct {
		name                string
		status              wire.Status
		accepted, hasReport bool
		want                error
	}{
		{"other generation", changed, false, false, protocol.ErrIdentity},
		{"malformed status", badTime, false, false, hostretention.ErrInvalid},
		{"accepted mutation", status, true, false, hostretention.ErrInvalid},
		{"unexpected report", status, false, true, hostretention.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateRetentionReply(epoch, tc.status, tc.accepted, "invalid_control", tc.hasReport); !errors.Is(err, tc.want) {
				t.Fatalf("unexpected downgrade disposition: %v", err)
			}
		})
	}
}
