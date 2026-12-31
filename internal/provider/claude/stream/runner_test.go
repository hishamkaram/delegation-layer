package stream

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The scripts below play Claude's side of the pipe. Each read blocks until
// Delegate writes, so they prove the order of real input and output.
const (
	scriptStart = `take() { IFS= read -r line || exit 41; case "$line" in *"$1"*) ;; *) exit 42 ;; esac; }
say() { printf '%s\n' "$1"; }
ended() { if IFS= read -r line; then exit 43; fi; }
take '"subtype":"initialize"'
say '{"type":"control_response","response":{"subtype":"success","request_id":"delegate-initialize","response":{}}}'
take '"content":"the brief"'
`
	scriptGuidance = "take '" + `"uuid":"` + firstNative + `"` + "'\n"
	scriptOrder    = "take 'get_binary_version'\n"
)

func says(lines ...string) string {
	var script strings.Builder
	for _, line := range lines {
		script.WriteString("say '" + line + "'\n")
	}
	return script.String()
}

// TestRunnerDeliversGuidanceAndClosesInOrder runs the real runner loop, pipe,
// journal, and publication against a scripted Claude.
func TestRunnerDeliversGuidanceAndClosesInOrder(t *testing.T) {
	brief := clstreamfixture.CallerAttribution(0, clstreamfixture.BriefID)
	start := scriptStart + says(interactiveRunning, guidanceInit(clcontract.Mode), clstreamfixture.EchoLine(clstreamfixture.BriefID))
	both := framed(responseSection(0, "caller", "caller answer"), responseSection(1, "guidance", "guided"))
	guided := says(interactiveRunning, guidanceInit(clcontract.Mode), guidanceResult("guided", 1, firstNative), interactiveIdle)
	for _, tc := range []struct{ name, script, want, state string }{
		{
			"inside a tool", start + says(toolUse) + scriptGuidance + says(toolResult, clstreamfixture.EchoLine(firstNative), callerResult(brief), interactiveIdle) +
				scriptOrder + says(orderAnswer(1)) + "ended\n", "caller answer", "acknowledged",
		},
		{
			"after the final text", start + scriptGuidance + says(callerResult(brief), interactiveIdle) + scriptOrder + guided + says(orderAnswer(1)) + "ended\n",
			both, "acknowledged",
		},
		{
			"order answered before the turn it queued", start + scriptGuidance + says(callerResult(brief), interactiveIdle) + scriptOrder +
				says(interactiveRunning, orderAnswer(1)) + "sleep 0.3\n" + guided + "ended\n", both, "acknowledged",
		},
		{
			"dropped without a trace", start + scriptGuidance + says(callerResult(brief), interactiveIdle) + scriptOrder + says(orderAnswer(1)) + "ended\n",
			"caller answer", "sent",
		},
		{
			"ended before the order answer", start + scriptGuidance + "exec 0<&-\n" + says(callerResult(brief), interactiveIdle) + "sleep 0.3\n",
			"caller answer", "sent",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, answer, delivery := runScriptedClaude(t, tc.script)
			if err := errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError); err != nil {
				t.Fatal(err)
			}
			if result.Outcome == nil || result.Outcome.Verdict != task.VerdictCommitted || answer != tc.want || delivery.State != tc.state {
				t.Fatalf("outcome=%+v answer=%q delivery=%+v", result.Outcome, answer, delivery)
			}
		})
	}
}

func scriptedClaudeTask(t *testing.T, script string) (*taskdir.TaskDir, *taskdir.StartPermit, execution.Plan, *taskspec.TaskRecord) {
	t.Helper()
	registry, err := predicate.New(newInteractionInterpreter(clcontract.Mode))
	requireNoError(t, err)
	store, err := taskdir.InitStoreWithPredicates(filepath.Join(t.TempDir(), "state"), registry)
	requireNoError(t, err)
	t.Cleanup(func() { requireNoError(t, store.Close()) })
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	requireNoError(t, err)
	shell, err := filepath.EvalSymlinks("/bin/sh")
	requireNoError(t, err)
	path := filepath.Join(t.TempDir(), "claude.sh")
	requireNoError(t, os.WriteFile(path, []byte(script), 0o600))
	brief := []byte("the brief")
	config := taskrequest.TaskConfig{Permission: clcontract.Mode, Budget: "20s", Interactive: true}
	request := &taskspec.TaskRecord{SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: clsessionfixture.TaskID, Provider: clcontract.Provider, Mode: clcontract.Mode, CanonicalCwd: cwd, RequestedConfig: config, BudgetNanos: int64(20 * time.Second), BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief))}
	// The recorded session of the scripted output, not one derived from this store.
	request.PriorSession = &taskspec.PriorSession{Provider: clcontract.Provider, ConversationID: clsessionfixture.UUID, PredecessorTaskID: strings.Repeat("b", 32)}
	meta := &taskmeta.MetaRecord{SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: request.TaskID, RequestedConfig: config, EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("scripted-claude"))}, Containment: "fixture-only", Approval: "never", ProviderExecutable: shell, ProviderVersion: "fixture", PublisherBuild: "test", PublisherVersion: "test", Predicate: clcontract.InteractionReference(clcontract.Mode), SupervisorConfig: supervisorref.SupervisorRef{ConfigPath: "/fake/pueue.yml", ConfigDigest: taskdigest.ComputeSHA256([]byte("fixture")), Endpoint: "/fake/socket", ObservedVersion: "fixture"}, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	td, err := store.CreateTask(request.TaskID, request, brief, meta)
	requireNoError(t, err)
	t.Cleanup(func() { requireNoError(t, td.Close()) })
	permit, err := td.PrepareStart(0)
	requireNoError(t, err)
	t.Cleanup(func() { requireNoError(t, permit.Release()) })
	return td, permit, execution.Plan{Executable: shell, Arguments: []string{path}, Directory: cwd, Environment: os.Environ(), Predicate: meta.Predicate}, request
}

func runScriptedClaude(t *testing.T, script string) (outcome.Result, string, taskinteraction.InteractionDelivery) {
	t.Helper()
	td, permit, plan, request := scriptedClaudeTask(t, script)
	protocol, err := NewInteraction(*request, tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}, td.RecordProviderIdentity, plan.Predicate)
	requireNoError(t, err)
	submitted := make(chan error, 1)
	go func() { submitted <- submitWhenReady(td) }()
	result := execution.Run(td, permit, plan, execution.Options{Interaction: protocol})
	requireNoError(t, <-submitted)
	state, err := td.InteractionState()
	requireNoError(t, err)
	index := slices.IndexFunc(state.Deliveries, func(delivery taskinteraction.InteractionDelivery) bool { return delivery.MessageID == firstMessage })
	if index < 0 {
		t.Fatalf("no delivery: %+v", state)
	}
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictCommitted {
		return result, "", state.Deliveries[index]
	}
	reader, err := td.OpenPayload(result.Outcome)
	requireNoError(t, err)
	answer, err := io.ReadAll(reader)
	requireNoError(t, errors.Join(err, reader.Close()))
	return result, string(answer), state.Deliveries[index]
}

// submitWhenReady sends one message as soon as the session accepts it.
func submitWhenReady(td *taskdir.TaskDir) error {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if state, err := td.InteractionState(); err == nil && state.TurnID != "" {
			_, err = td.SubmitInteraction(taskinteraction.InteractionMessage{ID: firstMessage, Kind: "steer", Text: "mention 1874"})
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return errors.New("the session never became ready")
}

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
