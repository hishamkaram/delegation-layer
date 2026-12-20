package devices_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/system"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/internal/actionfixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestTrustPreservesExactFingerprintAndRequiresConfirmation(t *testing.T) {
	probe := &actionfixture.Backend{}
	action := actionfixture.Find(t, system.NewSection(probe, app.Arguments{Values: commandinput.Values{Root: "/state"}}, "/project").Actions, "devices-trust")
	a, err := action.Prepare(trustValues(action.Fields))
	if err != nil {
		t.Fatal(err)
	}
	if !action.Confirm || action.Kind != session.Effect {
		t.Fatal("trust was not explicitly confirmed")
	}
	action.Run(t.Context(), a)
	if len(probe.Devices) != 1 || probe.Devices[0].Fingerprint != "SHA256:exact-user-verified" || probe.Devices[0].Device != "review-host" {
		t.Fatalf("trust request changed: %+v", probe.Devices)
	}
}

func trustValues(fields []ui.Field) []string {
	values := make([]string, len(fields))
	for i, f := range fields {
		values[i] = f.Value
		switch f.Label {
		case "SSH alias":
			values[i] = "review-host"
		case "Host fingerprint":
			values[i] = "SHA256:exact-user-verified"
		}
	}
	return values
}
