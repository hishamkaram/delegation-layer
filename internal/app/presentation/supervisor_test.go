package presentation

import (
	"bytes"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
)

func TestPendingInstallationGuidance(t *testing.T) {
	response := supervisorview.New("status")
	response.SupervisorControl.NextAction = "inspect_installation_upgrade"
	response.SupervisorControl.State = "blocked"
	for _, jsonMode := range []bool{false, true} {
		var stdout, stderr bytes.Buffer
		code := Write(commandinput.Values{Command: "supervisor", JSON: jsonMode}, Outcome{Response: response, Code: 3}, &stdout, &stderr)
		if code != 3 || !strings.Contains(stdout.String(), "delegate upgrade --status") {
			t.Fatalf("pending operation has no safe next command: %s %s", stdout.String(), stderr.String())
		}
	}
}
