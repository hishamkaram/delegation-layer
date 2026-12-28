package preflight_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/system"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/internal/actionfixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestPreflightKeepsExactRequestedProviderAndOptions(t *testing.T) {
	probe := &actionfixture.Backend{}
	page, err := system.NewSection(probe, app.Arguments{Values: commandinput.Values{Root: "/state"}}, "/project").Load(t.Context(), ui.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range page.Entries[1].Actions {
		if action.ID == "preflight" {
			requirePreflightRequest(t, probe, action)
			return
		}
	}
	t.Fatal("provider preflight control missing")
}

func requirePreflightRequest(t *testing.T, probe *actionfixture.Backend, action ui.Action) {
	t.Helper()
	values := preflightValues(action.Fields)
	a, err := action.Prepare(values)
	if err != nil {
		t.Fatal(err)
	}
	if !action.Confirm || action.Kind != session.Effect {
		t.Fatal("preflight was not explicit")
	}
	action.Run(t.Context(), a)
	if len(probe.Preflights) != 1 {
		t.Fatal("preflight callback not routed")
	}
	sent := probe.Preflights[0]
	if sent.Provider != "claude:print" || sent.Config.Model != "provider-native-model" || sent.Config.Effort != "provider-native-effort" || sent.Config.Permission != "workspace-write" || sent.Cwd != "/target" || sent.Root != "/state" {
		t.Fatalf("request changed: %+v", sent)
	}
	if !sent.InteractionOmitted {
		t.Fatal("preflight chose a mode the form never showed")
	}
}

func preflightValues(fields []ui.Field) []string {
	values := make([]string, len(fields))
	for i, f := range fields {
		values[i] = f.Value
		switch f.Label {
		case "Model":
			values[i] = "provider-native-model"
		case "Effort":
			values[i] = "provider-native-effort"
		case "Permission":
			values[i] = "workspace-write"
		case "Working directory":
			values[i] = "/target"
		}
	}
	return values
}
