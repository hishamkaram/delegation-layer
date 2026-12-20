package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pressure"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedcase"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
)

const (
	managedRunnerConflictReason = "managed_workspace_runner_conflict"
	// invalidRequestMessage is the fixed public text every invalid_request shares.
	invalidRequestMessage = "Delegate could not accept the dispatch request."
	staleIdentityMessage  = "saved task identity"
)

// managedRunnerRequest is one public dispatch that selects a managed workspace
// and also names --runner. The runner is a real executable so only the
// ownership conflict, never a missing file, can refuse the request.
type managedRunnerRequest struct {
	name  string
	build func(root, cwd, brief, runner string) []string
}

func managedRunnerRequests() []managedRunnerRequest {
	isolation := func(root, cwd, brief string) []string {
		return []string{"dispatch", "--provider", "fixture:preflight", "--cwd", cwd, "--brief", brief, "--isolation", "git-worktree", "--permission", "read-only", "--budget", "1m"}
	}
	workspaceID := strings.Repeat("c", 32)
	existing := func(root, cwd, brief string) []string {
		return []string{"dispatch", "--provider", "fixture:preflight", "--brief", brief, "--workspace", workspaceID, "--permission", "read-only", "--budget", "1m"}
	}
	var requests []managedRunnerRequest
	for _, selector := range []struct {
		name string
		args func(root, cwd, brief string) []string
	}{{"isolation", isolation}, {"existing workspace", existing}} {
		requests = append(requests,
			managedRunnerRequest{name: selector.name + "/runner after command", build: func(root, cwd, brief, runner string) []string {
				return append(append([]string{"--root", root}, selector.args(root, cwd, brief)...), "--runner", runner)
			}},
			managedRunnerRequest{name: selector.name + "/runner before command", build: func(root, cwd, brief, runner string) []string {
				return append([]string{"--root", root, "--runner", runner}, selector.args(root, cwd, brief)...)
			}},
		)
	}
	return requests
}

type managedRunnerFixture struct {
	root, cwd, brief, runner string
	resources                *pressure.Checker
	deps                     Dependencies
}

func newManagedRunnerFixture(t *testing.T) managedRunnerFixture {
	t.Helper()
	resources := pressure.New(t, pressure.Script{Forbidden: true})
	fixture, deps, _ := newEarlyResourceDispatch(t, resources)
	runner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "custom-delegate-run")
	execfixture.WriteExecutable(t, runner, "custom runner")
	deps.Catalog = preflightcase.Catalog(t, fixture.Candidate)
	return managedRunnerFixture{
		root: fixture.Root, cwd: fixture.Cwd, brief: filepath.Join(fixture.Cwd, "brief.md"),
		runner: runner, resources: resources, deps: deps,
	}
}

// requireNoManagedAdmission proves the refusal happened before any state,
// resource sample, or provider preparation: the state root was never created.
func (f managedRunnerFixture) requireNoManagedAdmission(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat(f.root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected managed runner request created or opened the state root: %v", err)
	}
	if checks, scopes := f.resources.Calls(); checks != 0 || scopes != 0 {
		t.Fatalf("rejected request sampled resources: checks=%d scopes=%d", checks, scopes)
	}
}

func requireRunnerRequestFailure(t *testing.T, response controlresponse.Envelope, reason, stage, record, next string) {
	t.Helper()
	failure := response.Failure
	if failure == nil || failure.Code != "invalid_request" || failure.ReasonCode != reason || failure.Stage != stage || failure.NextAction != next || response.TaskRecord != record {
		t.Fatalf("runner request failure = record %q %+v, want invalid_request/%s at %s with %s and record %s", response.TaskRecord, failure, reason, stage, next, record)
	}
	if want := invalidRequestMessage; !strings.HasPrefix(response.Error, want) || !strings.Contains(response.Error, "omit --runner") || strings.Contains(response.Error, staleIdentityMessage) {
		t.Fatalf("runner request error is not actionable: %q", response.Error)
	}
}

func TestManagedWorkspaceRunnerConflictIsCorrectableJSON(t *testing.T) {
	for _, request := range managedRunnerRequests() {
		for _, explicitID := range []bool{false, true} {
			name := request.name + "/generated id"
			record, next := "not_created", "correct_request"
			if explicitID {
				name = request.name + "/explicit id"
				record, next = "unknown", "stop_and_report"
			}
			t.Run(name, func(t *testing.T) {
				fixture := newManagedRunnerFixture(t)
				args := request.build(fixture.root, fixture.cwd, fixture.brief, fixture.runner)
				if explicitID {
					args = append(args, "--id", strings.Repeat("f", 32))
				}
				var stdout, stderr bytes.Buffer
				code := Run(append(args, "--json"), &stdout, &stderr, fixture.deps)
				var response controlresponse.Envelope
				if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
					t.Fatalf("exit=%d stdout=%q stderr=%q: %v", code, &stdout, &stderr, err)
				}
				if code != 2 {
					t.Fatalf("exit=%d, want 2: %s", code, &stdout)
				}
				requireRunnerRequestFailure(t, response, managedRunnerConflictReason, "prepare-workspace", record, next)
				fixture.requireNoManagedAdmission(t)
			})
		}
	}
}

func TestManagedWorkspaceRunnerConflictIsCorrectableHuman(t *testing.T) {
	for _, request := range managedRunnerRequests() {
		t.Run(request.name, func(t *testing.T) {
			fixture := newManagedRunnerFixture(t)
			var stdout, stderr bytes.Buffer
			code := Run(request.build(fixture.root, fixture.cwd, fixture.brief, fixture.runner), &stdout, &stderr, fixture.deps)
			if code != 2 {
				t.Fatalf("exit=%d, want 2: stdout=%q stderr=%q", code, &stdout, &stderr)
			}
			if message := stderr.String(); !strings.Contains(message, invalidRequestMessage) || !strings.Contains(message, "omit --runner") || strings.Contains(message, staleIdentityMessage) || strings.Contains(message, "prepare the managed workspace") {
				t.Fatalf("human error is not actionable: %q", message)
			}
			if strings.Contains(stderr.String(), fixture.runner) {
				t.Fatal("human error exposed the runner path")
			}
			fixture.requireNoManagedAdmission(t)
		})
	}
}

func TestHelpDescribesRunnerAsAdvancedOverride(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"help"}, &stdout, &stderr, Dependencies{}); code != 0 {
		t.Fatalf("help exit = %d stderr=%q", code, &stderr)
	}
	// Padding is presentation; the path type and automatic-runner guidance
	// must remain together on the actual registered runner flag.
	var runnerHelp string
	for _, line := range strings.Split(stdout.String(), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "--runner ABS ") {
			runnerHelp = line
			break
		}
	}
	if !strings.Contains(runnerHelp, "Advanced custom runner override; omit for the automatic runner") {
		t.Fatalf("help does not describe --runner as an advanced override:\n%s", &stdout)
	}
	for _, flag := range []string{"--root ABS ", "--pueue-config ABS "} {
		if !strings.Contains(stdout.String(), flag) {
			t.Fatalf("help lost global flag %q", flag)
		}
	}
}

const continuationRunnerConflictReason = "continuation_runner_conflict"

// continueEntryPoint is the public command whose runner override this suite
// judges. Only continue reaches ValidateContinuationSelection (through
// tasklifecycle.ValidateContinuationMetadata at continue.go); dispatch
// --resume-task builds its continuation from the predecessor's records and
// never calls it, so a runner there is judged by dispatch's ordinary runner and
// provider inspection, not by the continuation comparison.
const continueEntryPoint = "continue --task"

// runWithRunner runs entryPoint with --runner placed before or after the
// command; the fixture's predecessor is the one real valid continuation source.
func runWithRunner(t *testing.T, fixture *recordedEnvironmentFixture, entryPoint, runner string, beforeCommand bool) (int, controlresponse.Envelope, string) {
	t.Helper()
	args := fixture.command().Arguments(t, entryPoint, fixture.supervisor.Binding().ConfigPath)
	if beforeCommand {
		args = slices.Insert(args, 2, "--runner", runner)
	} else {
		args = append(args, "--runner", runner)
	}
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr, fixture.deps)
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("%s exit=%d stdout=%q stderr=%q: %v", entryPoint, code, &stdout, &stderr, err)
	}
	return code, response, stderr.String()
}

func TestContinuationRunnerOverrideMismatchIsCorrectable(t *testing.T) {
	testCase := recordedcase.All()[0]
	for _, beforeCommand := range []bool{false, true} {
		t.Run("before="+strconv.FormatBool(beforeCommand), func(t *testing.T) {
			fixture := newRecordedEnvironmentFixture(t, testCase)
			other := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "other-delegate-run")
			execfixture.WriteExecutable(t, other, "other runner")
			code, response, _ := runWithRunner(t, fixture, continueEntryPoint, other, beforeCommand)
			if code != 2 {
				t.Fatalf("exit=%d response=%+v", code, response)
			}
			requireRunnerRequestFailure(t, response, continuationRunnerConflictReason, "validate-continuation", "not_created", "correct_request")
			if strings.Contains(response.Error, other) {
				t.Fatal("continuation error exposed the requested runner path")
			}
			fixture.assertPredecessorUnchanged(t)
			assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 0)
		})
	}
}

func TestContinuationRunnerOverrideMismatchHumanError(t *testing.T) {
	fixture := newRecordedEnvironmentFixture(t, recordedcase.All()[0])
	other := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "other-delegate-run")
	execfixture.WriteExecutable(t, other, "other runner")
	args := fixture.command().Arguments(t, continueEntryPoint, fixture.supervisor.Binding().ConfigPath)
	args = append(slices.DeleteFunc(args, func(arg string) bool { return arg == "--json" }), "--runner", other)
	var stdout, stderr bytes.Buffer
	if code := Run(args, &stdout, &stderr, fixture.deps); code != 2 {
		t.Fatalf("human continuation exit=%d stdout=%q stderr=%q", code, &stdout, &stderr)
	}
	if message := stderr.String(); !strings.Contains(message, invalidRequestMessage) || !strings.Contains(message, "omit --runner") || strings.Contains(message, staleIdentityMessage) || strings.Contains(message, other) {
		t.Fatalf("human continuation error is not actionable: %q", message)
	}
}

// TestContinuationRunnerOverrideEqualOrOmittedIsAdmitted keeps the accepted
// cases: the predecessor's own recorded runner and no override both admit.
func TestContinuationRunnerOverrideEqualOrOmittedIsAdmitted(t *testing.T) {
	testCase := recordedcase.All()[0]
	for _, override := range []string{"omitted", "equal"} {
		t.Run(override, func(t *testing.T) {
			fixture := newRecordedEnvironmentFixture(t, testCase)
			var code int
			var response controlresponse.Envelope
			if override == "omitted" {
				code, response = fixture.run(t, continueEntryPoint, fixture.supervisor.Binding().ConfigPath)
			} else {
				code, response, _ = runWithRunner(t, fixture, continueEntryPoint, fixture.runner, false)
			}
			if code != 0 || response.TaskRecord != "created" || response.TaskID == "" || response.Failure != nil {
				t.Fatalf("exit=%d response=%+v", code, response)
			}
			fixture.assertPredecessorUnchanged(t)
			assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 1)
		})
	}
}

// TestObservationIgnoresRunnerOverrideThatContinueRefuses proves the refusal
// belongs to continuation alone: status and collect behave identically with and
// without a different --runner on the same valid predecessor, while continue
// with that value is refused.
func TestObservationIgnoresRunnerOverrideThatContinueRefuses(t *testing.T) {
	fixture := newRecordedEnvironmentFixture(t, recordedcase.All()[0])
	other := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "other-delegate-run")
	execfixture.WriteExecutable(t, other, "other runner")
	observe := func(command string, extra ...string) (int, controlresponse.Envelope) {
		var stdout, stderr bytes.Buffer
		args := append([]string{command, fixture.predecessorID, "--root", fixture.root, "--json"}, extra...)
		code := Run(args, &stdout, &stderr, fixture.deps)
		var response controlresponse.Envelope
		if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
			t.Fatalf("%s exit=%d stdout=%q stderr=%q: %v", command, code, &stdout, &stderr, err)
		}
		return code, response
	}
	for _, command := range []string{"status", "collect"} {
		plainCode, plain := observe(command)
		overrideCode, override := observe(command, "--runner", other)
		if plainCode != overrideCode || plain.Status != override.Status || plain.Publication != override.Publication || (plain.Failure == nil) != (override.Failure == nil) {
			t.Fatalf("%s changed with a runner override: plain=%d %+v override=%d %+v", command, plainCode, plain, overrideCode, override)
		}
		if plainCode != 0 || plain.Publication != "committed" || plain.Outcome == nil {
			t.Fatalf("%s did not observe the valid predecessor: exit=%d %+v", command, plainCode, plain)
		}
	}
	code, refused, _ := runWithRunner(t, fixture, continueEntryPoint, other, false)
	if code != 2 || refused.Failure == nil || refused.Failure.ReasonCode != continuationRunnerConflictReason {
		t.Fatalf("continue accepted the different runner: exit=%d %+v", code, refused)
	}
	fixture.assertPredecessorUnchanged(t)
}
