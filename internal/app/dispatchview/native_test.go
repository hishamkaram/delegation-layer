package dispatchview_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestRunNativeProfileRefusesBeforeBinding(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	briefPath := filepath.Join(t.TempDir(), "brief.md")
	testfile.Write(t, briefPath, []byte("dispatch brief"))
	missingSupervisor := filepath.Join(t.TempDir(), "pueue")
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{
		"dispatch", "--budget", "1m", "--json", "--root", root,
		"--pueue-config", filepath.Join(t.TempDir(), "missing.yml"),
		"--provider", "codex:exec", "--brief", briefPath, "--cwd", filepath.Dir(briefPath),
		"--id", strings.Repeat("a", 32), "--runner", filepath.Join(t.TempDir(), "runner"),
	}, &stdout, &stderr, app.Dependencies{
		ResourceChecker:             resourcecheck.Clear(),
		InitialSupervisorExecutable: missingSupervisor,
		// The owned empty PATH keeps host-installed provider CLIs out of the
		// native catalog lookup, so the refusal never depends on the machine.
		Environment: []string{"HOME=" + supervisorfixturepaths.CanonicalTempDir(t), "PATH=" + t.TempDir()},
	})
	if code != 2 {
		t.Fatalf("native refusal exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.SchemaVersion != commandoutput.SchemaVersion || response.Command != "dispatch" {
		t.Fatalf("unexpected response identity: %+v", response)
	}
	if response.Failure == nil || response.Failure.Code != "provider_unavailable" ||
		response.Failure.Stage != "prepare-provider" || response.TaskRecord != "unknown" ||
		response.Failure.NextAction != "stop_and_report" {
		t.Fatalf("profile refusal was not expressed through the dispatch contract: %+v", response)
	}
	if strings.Contains(response.Error, providercontract.ErrProfileUnavailable.Error()) {
		t.Fatalf("JSON response exposed internal provider diagnostics: %+v", response)
	}
	tasks, err := os.ReadDir(filepath.Join(root, "tasks"))
	if err == nil && len(tasks) != 0 {
		t.Fatalf("native refusal created task authority: %v", tasks)
	}
}
