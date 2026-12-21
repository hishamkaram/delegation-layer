package system

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/internal/actionfixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestSystemLoadIsStaticAndControlsAreComplete(t *testing.T) {
	probe := &actionfixture.Backend{}
	section := NewSection(probe, app.Arguments{Values: commandinput.Values{Root: "/state"}}, "/project")
	page, err := section.Load(t.Context(), ui.PageRequest{})
	if err != nil || probe.StaticCalls != 1 || len(page.Entries) != 2 || len(probe.Devices) != 0 {
		t.Fatalf("static load=%+v err=%v", page, err)
	}
	found := make(map[string]bool)
	for _, action := range section.Actions {
		if found[action.ID] {
			t.Fatalf("duplicate control %s", action.ID)
		}
		found[action.ID] = true
	}
	for _, id := range []string{"supervisor-migrate", "supervisor-ensure-owner", "supervisor-stop-owner", "scheduler-stop", "scheduler-migrate", "doctor", "devices-probe", "devices-trust", "workspace-exec", "workspace-forget", "checkpoint-create", "checkpoint-remove", "remote-reconcile", "remote-usage", "remote-retire-preview", "remote-retire-apply"} {
		if !found[id] {
			t.Errorf("missing control %s", id)
		}
	}
	if found["scheduler-serve"] || found["scheduler-run"] {
		t.Fatal("foreground scheduler launcher entered the action inventory")
	}
}
