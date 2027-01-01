package ccrentry

import (
	"bytes"
	"encoding/json"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/ccrprofile"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/successorhistory"
	"github.com/hishamkaram/delegation-layer/internal/config"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Invocation(t *testing.T, entryPoint string, fixture successorhistory.State, workspace, briefPath string, predecessor *taskspec.TaskRecord, testCase ccrprofile.Case) (args []string, wantCode int, wantStage string) {
	t.Helper()
	args = []string{"--root", fixture.Store.Root}
	switch entryPoint {
	case "continue --task":
		args = append(args, "continue", "--budget", "1m", "--task", predecessor.TaskID, "--model", testCase.Model, "--json")
		return args, 2, "resolve-predecessor"
	case "dispatch --resume":
		args = append(args, "dispatch", "--provider", ccrcontract.Provider, "--brief", briefPath, "--cwd", workspace,
			"--resume-task", predecessor.TaskID, "--model", testCase.Model, "--permission", config.ModeReadOnly,
			"--budget", "1m0s", "--interactive=false", "--json")
		return args, 2, "resolve-predecessor"
	default:
		t.Fatalf("unknown CCR continuation entrypoint %q", entryPoint)
		return nil, 0, ""
	}
}

func RequireResponse(t *testing.T, entryPoint string, code int, stdout, stderr *bytes.Buffer, wantCode int, wantStage string) {
	t.Helper()
	if code != wantCode || stderr.Len() != 0 {
		t.Fatalf("%s exit=%d stdout=%q stderr=%q", entryPoint, code, stdout.String(), stderr.String())
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.TaskRecord != "not_created" || response.Failure == nil || response.Failure.Stage != wantStage {
		t.Fatalf("%s changed state before supervisor recovery: %+v", entryPoint, response)
	}
}
