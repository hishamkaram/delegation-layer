package interaction_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxinteraction "github.com/hishamkaram/delegation-layer/internal/provider/codex/interaction"
	cxfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/evidencefixture"
	cxoutcome "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/outcome"
	cxprofile "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	authdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/authentication"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

// recordedSession rebuilds a saved task of an earlier revision.
func recordedSession(t *testing.T, revision cxinteraction.Revision) *liveSession {
	t.Helper()
	request, now, fresh := interactiveRequest(t, cxcontract.Mode)
	meta := cxprofile.Meta(fresh)
	meta.Predicate = revision.Reference(cxcontract.Mode)
	candidate, err := codex.PrepareExistingCandidate(request, meta, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	return startLiveSession(t, cxprofile.Finalize(t, candidate, now), tasksession.SessionExpectation{}, nil)
}

func usageUpdate(turnID string, input, output int) string {
	return rootNotification("thread/tokenUsage/updated", fmt.Sprintf(`,"turnId":%q,"tokenUsage":{"total":{"totalTokens":%d,"inputTokens":%d,"cachedInputTokens":0,"cacheWriteInputTokens":0,"outputTokens":%d,"reasoningOutputTokens":0}}`, turnID, input+output, input, output))
}

func TestUsageCountsOnlyTheTaskTurn(t *testing.T) {
	complete := rootTurnCompleted("turn-1", `"status":"completed"`)
	failed := rootTurnCompleted("turn-1", `"status":"failed"`)
	otherThread := strings.Replace(usageUpdate("turn-1", 900, 90), "123e4567", "923e4567", 1)
	for name, test := range map[string]struct {
		lines         []string
		verdict       string
		reliability   string
		input, output int64
		warnings      int
	}{
		"resumed totals of an older turn":    {[]string{usageUpdate("turn-0", 500, 50), usageUpdate("turn-1", 10, 4), usageUpdate("turn-1", 16, 9), finalMessage("item-1", traceAnswer), complete}, task.VerdictCommitted, taskusage.UsageReliabilityReported, 16, 9, 0},
		"another thread and after the end":   {[]string{otherThread, usageUpdate("turn-1", 10, 4), finalMessage("item-1", traceAnswer), complete, usageUpdate("turn-1", 99, 99)}, task.VerdictCommitted, taskusage.UsageReliabilityReported, 10, 4, 0},
		"unreadable update keeps the answer": {[]string{usageUpdate("turn-1", 10, 4), rootNotification("thread/tokenUsage/updated", `,"turnId":7`), finalMessage("item-1", traceAnswer), complete}, task.VerdictCommitted, taskusage.UsageReliabilityUnreliable, 10, 4, 1},
		"failed turn":                        {[]string{usageUpdate("turn-1", 10, 4), failed}, task.VerdictRejected, taskusage.UsageReliabilityUnreliable, 10, 4, 0},
	} {
		t.Run(name, func(t *testing.T) {
			result, _ := traceRun{revision: cxinteraction.Current, lines: joinTrace(nativeSetupTrace(), test.lines)}.evaluate(t)
			if result.Verdict != test.verdict || len(result.Usage) != 1 {
				t.Fatalf("result=%+v", result)
			}
			usage := result.Usage[0]
			if usage.Reliability != test.reliability || usage.InputTokens == nil || *usage.InputTokens != test.input || usage.OutputTokens == nil || *usage.OutputTokens != test.output {
				t.Fatalf("usage=%+v", usage)
			}
			if warnings := usageWarnings(result.Diagnostics); warnings != test.warnings {
				t.Fatalf("diagnostics=%+v", result.Diagnostics)
			}
		})
	}
	recorded, _ := traceRun{revision: cxinteraction.Tolerant, lines: joinTrace(nativeSetupTrace(), standardTurnTrace())}.evaluate(t)
	if recorded.Verdict != task.VerdictCommitted || len(recorded.Usage) != 0 || len(recorded.Diagnostics) != 0 {
		t.Fatalf("recorded revision gained usage: %+v", recorded)
	}
}

func usageWarnings(diagnostics []outputdiagnostic.OutputDiagnostic) int {
	count := 0
	for _, diagnostic := range diagnostics {
		if diagnostic.Code == "optional_usage_unavailable" {
			count++
		}
	}
	return count
}

func TestRequestedSettingsAreConfirmedBeforeTheBriefIsSent(t *testing.T) {
	const reported = `"sandbox":{"type":"traceSandbox"}`
	for name, test := range map[string]struct {
		response string
		want     error
	}{
		"confirmed":       {`"model":"wanted","reasoningEffort":"high",` + reported, nil},
		"another model":   {`"model":"other","reasoningEffort":"high",` + reported, cxoutcome.ErrModelUnconfirmed},
		"another effort":  {`"model":"wanted","reasoningEffort":"low",` + reported, cxoutcome.ErrEffortUnconfirmed},
		"missing effort":  {`"model":"wanted","reasoningEffort":null,` + reported, cxoutcome.ErrEffortUnconfirmed},
		"another sandbox": {`"model":"wanted","reasoningEffort":"high","sandbox":{"type":"workspaceWrite"}`, cxoutcome.ErrSandboxUnconfirmed},
	} {
		t.Run(name, func(t *testing.T) {
			request, now := cxprofile.Reconstruction(t)
			request.RequestedConfig.Model, request.RequestedConfig.Effort = "wanted", "high"
			_, _, profile := prepareInteractive(t, request, now, cxcontract.Mode)
			recorded := 0
			session := startLiveSession(t, profile, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { recorded++; return nil })
			session.feedAll(t, handledSetupTrace()[:1])
			requireRequestedSettings(t, session.outbound)
			sent := len(session.outbound)
			_, err := session.feed(fmt.Sprintf(`{"id":"delegate-thread","result":{"thread":{"id":%q},"cwd":%q,%s}}`, cxfixture.ThreadID, traceDirectory, test.response))
			if !errors.Is(err, test.want) || (test.want == nil && err != nil) {
				t.Fatalf("err=%v, want %v", err, test.want)
			}
			if accepted := test.want == nil; accepted != (recorded == 1) || accepted != (len(session.outbound) == sent+1) {
				t.Fatalf("recorded=%d outbound=%d after %d", recorded, len(session.outbound), sent)
			}
		})
	}
}

func requireRequestedSettings(t *testing.T, frames [][]byte) {
	t.Helper()
	for _, frame := range frames {
		var sent struct {
			Method string
			Params struct {
				Model, Sandbox string
				Config         map[string]string
			}
		}
		if json.Unmarshal(frame, &sent) == nil && sent.Method == "thread/start" {
			if sent.Params.Model != "wanted" || sent.Params.Sandbox != cxcontract.Mode || sent.Params.Config["model_reasoning_effort"] != "high" {
				t.Fatalf("thread request=%s", frame)
			}
			return
		}
	}
	t.Fatalf("no thread request in %q", frames)
}

func TestRefusedLoginIsNamedOnlyWhenItIsTheCause(t *testing.T) {
	const refused = `{"message":"m","codexErrorInfo":{"httpConnectionFailed":{"httpStatusCode":401}}}`
	const exhausted = `{"message":"m","codexErrorInfo":"usageLimitExceeded"}`
	fatal := func(failure string) string {
		return rootNotification("error", `,"turnId":"turn-1","willRetry":false,"error":`+failure)
	}
	failedWith := func(failure string) string {
		return rootTurnCompleted("turn-1", `"status":"failed","error":`+failure)
	}
	retried := rootNotification("error", `,"turnId":"turn-1","willRetry":true,"error":`+refused)
	complete := rootTurnCompleted("turn-1", `"status":"completed"`)
	sealed := func(alter func(*exitrecord.ProviderExitRecord)) func(*exitrecord.ProviderExitRecord) {
		return func(seal *exitrecord.ProviderExitRecord) {
			seal.Error = exectransport.InteractionFault(cxoutcome.ErrInteractiveTurnIncomplete)
			if alter != nil {
				alter(seal)
			}
		}
	}
	for name, test := range map[string]struct {
		lines    []string
		seal     func(*exitrecord.ProviderExitRecord)
		revision cxinteraction.Revision
		want     bool
	}{
		"both reports":           {lines: []string{fatal(refused), failedWith(refused)}, seal: sealed(nil), want: true},
		"turn result only":       {lines: []string{failedWith(refused)}, seal: sealed(nil), want: true},
		"another failure":        {lines: []string{fatal(exhausted), failedWith(exhausted)}, seal: sealed(nil)},
		"retry then other cause": {lines: []string{retried, failedWith(exhausted)}, seal: sealed(nil)},
		"retry then success":     {lines: []string{retried, finalMessage("item-1", traceAnswer), complete}},
		"another protocol fault": {lines: []string{failedWith(refused)}, seal: sealed(func(s *exitrecord.ProviderExitRecord) { s.Error = "interactive protocol fault" })},
		"process failed as well": {lines: []string{failedWith(refused)}, seal: sealed(func(s *exitrecord.ProviderExitRecord) { s.ExitCode = 2 })},
		"recorded by v3":         {lines: []string{failedWith(refused)}, seal: sealed(nil), revision: cxinteraction.Tolerant},
	} {
		t.Run(name, func(t *testing.T) {
			revision := test.revision
			if revision == 0 {
				revision = cxinteraction.Current
			}
			result, _ := traceRun{revision: revision, lines: joinTrace(nativeSetupTrace(), test.lines), seal: test.seal}.evaluate(t)
			if got := authdiagnostic.HasProviderAuthenticationFailure(result.Diagnostics); got != test.want || (test.want && result.Verdict != task.VerdictRejected) {
				t.Fatalf("named=%t want=%t result=%+v", got, test.want, result)
			}
		})
	}
}
