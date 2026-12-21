package recordedrunner

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/envsnapshot"
)

// helperKey names the environment variable that carries one
// Request to the re-executed installed test binary.
const helperKey = "DELEGATE_TEST_RECORDED_ENVIRONMENT_RUNNER"

// timeout bounds one re-executed runner, including its provider.
const timeout = 2 * time.Minute

// Request is what the re-executed runner needs to rebuild the
// fixture's production dependencies: the case selects the catalog, and the
// remaining fields name the state root, task, fake supervisor, and result file.
type Request struct {
	Case             string `json:"case"`
	Root             string `json:"root"`
	TaskID           string `json:"task_id"`
	Runner           string `json:"runner"`
	SupervisorClient string `json:"supervisor_client"`
	CommandLog       string `json:"command_log"`
	StatusPath       string `json:"status_path"`
	Result           string `json:"result"`
}

// Result is the re-executed runner's observable result.
type Result struct {
	Code        int    `json:"code"`
	Err         string `json:"err"`
	Starts      int    `json:"starts"`
	Verdict     string `json:"verdict"`
	Publication string `json:"publication"`
}

func Read(t *testing.T) Request {
	t.Helper()
	raw := os.Getenv(helperKey)
	if raw == "" {
		t.Skip("subprocess helper")
	}
	var request Request
	if err := json.Unmarshal([]byte(raw), &request); err != nil {
		t.Fatal(err)
	}
	return request
}

func (request Request) Write(t *testing.T, result Result) {
	t.Helper()
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(request.Result, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Run publishes the successor's Running supervisor row and
// executes the installed runner binary once as a bounded child process, as
// the supervisor would. The child runs the production runner entry, whose
// managed-runner identity gate observes the protected installed path.

func (r Request) Run(t *testing.T, rootID string, meta *metarecord.MetaRecord) Result {
	t.Helper()
	if meta.RunnerOwnership != metarecord.RunnerOwnershipManaged || meta.RunnerExecutable != r.Runner {
		t.Fatalf("successor runner ownership=%q is not the installed protected runner", meta.RunnerOwnership)
	}

	runnerqueue.Running(t, r.StatusPath, rootID, r.TaskID, 7)
	r.Result = filepath.Join(filepath.Dir(r.Root), "runner-result.json")
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	// The child's own test deadline bounds it; CombinedOutput reaps it.
	child := exec.Command(r.Runner, "-test.run", "^TestRecordedEnvironmentRunnerHelper$", "-test.count=1",
		"-test.timeout", timeout.String())
	environment := os.Environ()
	raceOptions := controlenv.RaceOptions(envsnapshot.Value(environment, "GORACE"))
	// exec.Cmd uses the last duplicate key, preserving every launch selector.
	child.Env = append(environment, "GORACE="+raceOptions, helperKey+"="+string(encoded))
	if output, runErr := child.CombinedOutput(); runErr != nil {
		t.Fatalf("installed runner: %v: %s", runErr, output)
	}
	data, err := os.ReadFile(r.Result)
	if err != nil {
		t.Fatal(err)
	}
	var result Result
	if err = json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result
}
