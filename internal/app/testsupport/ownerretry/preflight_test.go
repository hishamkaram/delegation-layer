package ownerretry

import (
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/runtimerestart"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorupgrade"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
)

func TestRuntimeRestartCLIRepeatOwnerRequiresCleanPreflight(t *testing.T) {
	root := strings.Repeat("a", 32)
	pending := func() controlresponse.Envelope {
		return controlresponse.Envelope{
			Command: "supervisor", SchemaVersion: commandoutput.SchemaVersion, RootID: root,
			SupervisorControl: &controlresponse.SupervisorControl{
				Action: "ensure-owner", State: "blocked", NextAction: "repeat_supervisor_ensure_owner",
			},
		}
	}
	if !Repeat(root, pending(), 3, nil) {
		t.Fatal("clean pending preflight did not permit the instructed repeat")
	}
	if Repeat("", pending(), 3, nil) || Repeat(root, pending(), 1, nil) ||
		Repeat(root, pending(), 3, os.ErrClosed) {
		t.Fatal("uninitialized owner, wrong exit or independent fault authorized a repeat")
	}
	for _, test := range []struct {
		name   string
		mutate func(*controlresponse.Envelope)
	}{
		{"foreign root", func(r *controlresponse.Envelope) { r.RootID = strings.Repeat("b", 32) }},
		{"other command", func(r *controlresponse.Envelope) { r.Command = "status" }},
		{"schema", func(r *controlresponse.Envelope) { r.SchemaVersion++ }},
		{"ready", func(r *controlresponse.Envelope) { r.Status = "owner_ready" }},
		{"error", func(r *controlresponse.Envelope) { r.Error = "public failure" }},
		{"truncated error", func(r *controlresponse.Envelope) { r.ErrorTruncated = true }},
		{"failure", func(r *controlresponse.Envelope) { r.Failure = &failureview.Failure{} }},
		{"control fault", func(r *controlresponse.Envelope) { r.ControlFact = &controlresponse.ControlFact{} }},
		{"missing control", func(r *controlresponse.Envelope) { r.SupervisorControl = nil }},
		{"other action", func(r *controlresponse.Envelope) { r.SupervisorControl.Action = "restart" }},
		{"other state", func(r *controlresponse.Envelope) { r.SupervisorControl.State = "pending" }},
		{"stop", func(r *controlresponse.Envelope) { r.SupervisorControl.NextAction = "stop_and_report" }},
		{"busy", func(r *controlresponse.Envelope) { r.SupervisorControl.ReasonCode = "owner_busy" }},
		{"upgrade", func(r *controlresponse.Envelope) { r.SupervisorControl.Upgrade = &supervisorupgrade.Response{} }},
		{"restart", func(r *controlresponse.Envelope) { r.SupervisorControl.RuntimeRestart = &runtimerestart.Response{} }},
		{"migration", func(r *controlresponse.Envelope) { r.SupervisorControl.MigrationPhase = "migrating" }},
		{"later diagnostic", func(r *controlresponse.Envelope) { r.SupervisorControl.DiagnosticSnapshotAt = "2026-12-01T00:00:00Z" }},
		{"blocker", func(r *controlresponse.Envelope) {
			r.SupervisorControl.FirstBlocker = &supervisormaintenance.MaintenanceBlocker{}
		}},
		{"client failure", func(r *controlresponse.Envelope) {
			r.SupervisorControl.ClientFailures = []supervisorfailure.ClientFailure{{}}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := pending()
			test.mutate(&response)
			if Repeat(root, response, 3, nil) {
				t.Fatal("unsafe repeat")
			}
		})
	}
}
