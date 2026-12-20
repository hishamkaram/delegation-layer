package restartcommand_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

func TestSupervisorRuntimeRestartCommandsNeverInitializeMissingRoot(t *testing.T) {
	for _, action := range []string{"restart", "preflight"} {
		t.Run(action, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "missing")
			args := []string{"supervisor", "status", "--runtime-restart", "--root", root, "--json"}
			if action == "restart" {
				token := "v1:" + strings.Repeat("a", 32) + ":1:" + strings.Repeat("b", 32) + ":" + strings.Repeat("c", 64)
				args = []string{"supervisor", "restart", "--from-startup", token, "--root", root, "--json"}
			}
			var stdout, stderr bytes.Buffer
			code := app.Run(args, &stdout, &stderr, app.Dependencies{})
			var response controlresponse.Envelope
			if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
				t.Fatalf("invalid command response: code%d stderr%q: %v", code, stderr.String(), err)
			}
			if code != 1 || response.SupervisorControl == nil || response.SupervisorControl.State == "restarted" {
				t.Fatalf("missing root became a completed restart: code%d %+v", code, response)
			}
			if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("restart observation initialized state: %v", err)
			}
			if strings.Contains(response.Error, root) || strings.Contains(stderr.String(), root) {
				t.Fatal("restart command disclosed its private root")
			}
		})
	}
}
