package restartreply

import (
	"strings"
	"testing"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/runtimerestart"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

func TestRuntimeRestartCLIPendingDiagnosticIsExact(t *testing.T) {
	original := infrarestart.RuntimeRestartReference{RootID: strings.Repeat("a", 32), Startup: infrastartup.StartupReference{
		Sequence: 1, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64),
	}}
	token, err := infrarestart.FormatRuntimeRestartReference(original)
	if err != nil {
		t.Fatal(err)
	}
	arguments := []string{"restart", "--from-startup", token}
	for _, test := range []struct {
		name   string
		code   int
		mutate func(*controlresponse.Envelope)
		want   bool
	}{
		{name: "accepted pending diagnostic", code: 3, want: true},
		{name: "hard failure", code: 1},
		{name: "blocked", code: 3, mutate: func(response *controlresponse.Envelope) { response.SupervisorControl.State = "blocked" }},
		{name: "foreign root", code: 3, mutate: func(response *controlresponse.Envelope) { response.RootID = strings.Repeat("d", 32) }},
		{name: "unknown report", code: 3, mutate: func(response *controlresponse.Envelope) { response.SupervisorControl.RuntimeRestart.Phase = "unknown" }},
		{name: "foreign reference", code: 3, mutate: func(response *controlresponse.Envelope) {
			response.SupervisorControl.RuntimeRestart.FromStartup = "unknown"
		}},
		{name: "unsupported schema", code: 3, mutate: func(response *controlresponse.Envelope) { response.SchemaVersion++ }},
		{name: "private diagnostic", code: 3, mutate: func(response *controlresponse.Envelope) { response.Error = "/private/fixture: observation pending" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := controlresponse.Envelope{
				SchemaVersion: commandoutput.SchemaVersion, Command: "supervisor", RootID: original.RootID, Error: "Observation remains pending.",
				SupervisorControl: &controlresponse.SupervisorControl{
					Action: "restart", State: "pending", NextAction: "repeat_same_restart",
					RuntimeRestart: &runtimerestart.Response{FromStartup: token, Phase: infrarestart.RuntimeRestartShutdownPending},
				},
			}
			if test.mutate != nil {
				test.mutate(&response)
			}
			if accepted := PendingDiagnostic(response, test.code, arguments); accepted != test.want {
				t.Fatalf("pending CLI diagnostic acceptance = %t; want %t", accepted, test.want)
			}
		})
	}
}
