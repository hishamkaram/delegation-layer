package stream

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	"github.com/hishamkaram/delegation-layer/internal/provider/testsupport/scriptfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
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
			"blocked by a hook", start + scriptGuidance + says(callerResult(brief), interactiveRunning, guidanceInit(clcontract.Mode), clstreamfixture.BlockedGuidanceLine(1, firstNative), interactiveIdle) +
				scriptOrder + says(orderAnswer(1)) + "ended\n", "caller answer", "rejected",
		},
		{
			"beside a refused tool", start + says(deniedLine) + "take '\"behavior\":\"deny\"'\n" + says(deniedEcho) + scriptGuidance +
				says(clstreamfixture.EchoLine(firstNative), callerResult(brief), interactiveIdle) + scriptOrder + says(orderAnswer(1)) + "ended\n", "caller answer", "acknowledged",
		},
		{
			"ended before the order answer", start + scriptGuidance + "exec 0<&-\n" + says(callerResult(brief), interactiveIdle) + "sleep 0.3\n",
			"caller answer", "sent",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			played, state := runScriptedClaude(t, tc.script)
			result := played.Result
			if err := errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError); err != nil {
				t.Fatal(err)
			}
			if result.Outcome == nil || result.Outcome.Verdict != task.VerdictCommitted || played.Answer != tc.want || state != tc.state {
				t.Fatalf("outcome=%+v answer=%q delivery=%s", result.Outcome, played.Answer, state)
			}
		})
	}
}

// runScriptedClaude steers once and returns the state of that delivery.
func runScriptedClaude(t *testing.T, script string) (scriptfixture.Played, string) {
	t.Helper()
	request := taskspec.TaskRecord{TaskID: clsessionfixture.TaskID, Provider: clcontract.Provider, Mode: clcontract.Mode, RequestedConfig: taskrequest.TaskConfig{Permission: clcontract.Mode}}
	// The recorded session of the scripted output, not one derived from this store.
	request.PriorSession = &taskspec.PriorSession{Provider: clcontract.Provider, ConversationID: clsessionfixture.UUID, PredecessorTaskID: strings.Repeat("b", 32)}
	played := scriptfixture.Play(t, []predicate.Interpreter{newInteractionInterpreter(clcontract.Mode)}, request, func(request taskspec.TaskRecord) scriptfixture.Launch {
		shell, err := filepath.EvalSymlinks("/bin/sh")
		path := filepath.Join(t.TempDir(), "claude.sh")
		if err = errors.Join(err, os.WriteFile(path, []byte(script), 0o600)); err != nil {
			t.Fatal(err)
		}
		reference := clcontract.InteractionReference(clcontract.Mode)
		return scriptfixture.Launch{
			Plan: execution.Plan{Executable: shell, Arguments: []string{path}, Directory: request.CanonicalCwd, Environment: os.Environ(), Predicate: reference},
			Interaction: func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
				return NewInteraction(request, expected, record, reference)
			},
		}
	}, steer(firstMessage))
	if len(played.Deliveries) != 1 || played.Deliveries[0].MessageID != firstMessage {
		t.Fatalf("deliveries: %+v", played.Deliveries)
	}
	return played, played.Deliveries[0].State
}
