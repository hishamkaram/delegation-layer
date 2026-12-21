package queuedrepair

import (
	"bytes"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func RequireReceipts(t *testing.T, successor supervisorref.SupervisorRef, runner string, before, after map[string]string) {
	t.Helper()
	if len(after) != len(before)+1 {
		t.Fatalf("repair receipt count=%d, want original %d plus one B receipt", len(after), len(before))
	}
	for name, original := range before {
		if data, found := after[name]; !found || original != data {
			t.Fatalf("historical repair receipt %q changed or disappeared", name)
		}
	}
	for name, data := range after {
		if original, existed := before[name]; existed {
			if original != data {
				t.Fatalf("historical repair receipt %q changed", name)
			}
			continue
		}
		var receipt struct {
			SchemaVersion      int                             `json:"schema_version"`
			Revision           string                          `json:"revision"`
			Supervisor         supervisorref.SupervisorRef     `json:"supervisor"`
			RunnerExecutable   string                          `json:"runner_executable"`
			RunnerSHA256       string                          `json:"runner_sha256,omitempty"`
			ExecutableIdentity execidentity.ExecutableIdentity `json:"executable_identity,omitempty"`
		}
		if err := controlrecord.DecodeStrict([]byte(data), &receipt); err != nil || receipt.SchemaVersion != task.SchemaVersion || receipt.Revision != "managed-runner-v1" || receipt.Supervisor != successor || receipt.RunnerExecutable != runner || receipt.RunnerSHA256 != "" || receipt.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 {
			t.Fatalf("new repair receipt does not name repaired B and its installed runner: %+v err=%v", receipt, err)
		}
	}
}

func RequireNoMutation(t *testing.T, logPath string) {
	t.Helper()
	commands := testfile.Read(t, logPath)
	for _, command := range []string{"parallel", "edit", "add", "enqueue", "kill", "remove"} {
		if bytes.Contains(commands, []byte("B "+command+"\n")) {
			t.Fatalf("warm observation repeated queue mutation %s: %q", command, commands)
		}
	}
}
