package wire

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/installation"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
)

func TestInstallationHealthRejectsPrivateOrClientOnlyWireValues(t *testing.T) {
	for _, payload := range []installation.Health{
		{State: "available", Reason: "PRIVATE_VALUE"},
		{State: "available", Role: "PRIVATE_VALUE"},
		{State: "degraded", Reason: "PRIVATE_VALUE", Role: "delegate"},
		{State: "degraded", Reason: "installation_changed", Role: "PRIVATE_VALUE"},
		{State: "unknown", Reason: "PRIVATE_VALUE"},
		{State: "unknown", Reason: "installation_probe_pending", Role: "delegate"},
		{State: "unsupported", Reason: "installation_health_unsupported"},
	} {
		health, err := DecodeHealth(HealthResponse{Health: &payload})
		projected := protocol.ApplyInstallationHealth(protocol.Status{State: "ready", HostReady: true}, health)
		if !errors.Is(err, protocol.ErrIdentity) || projected.Ready || projected.LastError != "installation_health_invalid" || health != (installation.Health{State: "unknown", Reason: "installation_health_invalid"}) {
			t.Fatalf("invalid private wire values were retained: projected=%+v health=%+v err=%v", projected, health, err)
		}
	}
}

func TestInstallationHealthAcceptsNativeWireCombinations(t *testing.T) {
	for _, payload := range []installation.Health{
		{State: "available"},
		{State: "degraded", Reason: "installation_missing", Role: "delegate"},
		{State: "degraded", Reason: "installation_changed", Role: "delegate_run"},
		{State: "degraded", Reason: "installation_unusable", Role: "delegate"},
		{State: "unknown", Reason: "installation_observation_incomplete", Role: "delegate"},
		{State: "unknown", Reason: "installation_baseline_unavailable", Role: "delegate_run"},
		{State: "unknown", Reason: "installation_probe_pending"},
		{State: "unknown", Reason: "installation_host_stopping"},
	} {
		health, err := DecodeHealth(HealthResponse{Health: &payload})
		if err != nil || health != payload {
			t.Fatalf("native health combination refused: %+v %v", payload, err)
		}
	}
}
