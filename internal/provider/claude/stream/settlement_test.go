package stream

import (
	"errors"
	"testing"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clregistryfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/registryfixture"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	clpolicyversion "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/policy"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

const interactiveRequiresAction = `{"type":"system","subtype":"session_state_changed","state":"requires_action"}`

// closedInteractiveTrace is a validly closed interactive invocation: the
// principal result, then an idle session with no tracked agent or pending cycle.
func closedInteractiveTrace(mode string) []string {
	return []string{interactiveInitLine(mode), clstreamfixture.AttributedResultLine(clstreamfixture.TracePrincipalText, `,"result_index":0`, 1, "0.1"), interactiveIdle}
}

// reopenedFollowUp is a provider-native notification cycle after input closure:
// the same session wakes with a repeated init and answers with an attributed
// follow-up result.
func reopenedFollowUp(mode string) []string {
	return []string{interactiveInitLine(mode), interactiveAssistant("neutral"), clstreamfixture.AttributedResultLine("neutral", clstreamfixture.NotificationAttribution(1), 1, "0.2")}
}

type reopenedSettlementCase struct {
	name    string
	tail    []string
	settled bool
}

// reopenedSettlementCases states which evidence after input closure leaves the
// invocation settled under the strict end-of-stream rule shared by the retained
// interactive-v5 and the current interactive-v6 revisions. Only the current
// session state and tracked agents decide; the earlier closure does not. The
// frozen interactive-v4 revision never re-checks them at end of stream; see
// eofRevisionCases.
func reopenedSettlementCases(mode string) []reopenedSettlementCase {
	follow := reopenedFollowUp(mode)
	with := func(prefix []string, suffix ...string) []string {
		return append(append(append([]string{}, prefix...), follow...), suffix...)
	}
	return []reopenedSettlementCase{
		{name: "idle after follow-up", tail: with([]string{interactiveRunning}, interactiveIdle), settled: true},
		{name: "follow-up without final idle", tail: with([]string{interactiveRunning}), settled: false},
		{name: "action required after follow-up", tail: with([]string{interactiveRunning}, interactiveRequiresAction), settled: false},
		{name: "agent settled before follow-up", tail: with([]string{interactiveRunning, interactiveAgent, interactiveSettled}, interactiveIdle), settled: true},
		{name: "agent unsettled after follow-up", tail: with([]string{interactiveRunning, interactiveAgent}, interactiveIdle), settled: false},
	}
}

// forEachSettlementCase runs check for every settlement case under each strict
// revision, identified by its exact reference: the retained interactive-v5,
// interactive-v6, and interactive-v8, and the current interactive-v9.
func forEachSettlementCase(t *testing.T, check func(t *testing.T, mode string, reference predicateref.PredicateRef, tc reopenedSettlementCase)) {
	t.Helper()
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		for _, reference := range []predicateref.PredicateRef{clcontract.ScopedInteractionReference(mode), clcontract.AdvisoryInteractionReference(mode), clcontract.AuthenticationInteractionReference(mode), clcontract.InteractionReference(mode)} {
			for _, tc := range reopenedSettlementCases(mode) {
				t.Run(mode+"/"+reference.Version+"/"+tc.name, func(t *testing.T) { check(t, mode, reference, tc) })
			}
		}
	}
}

func TestStrictInteractiveSealedPredicatesRequireCurrentSettlementAfterClosure(t *testing.T) {
	registry := clregistryfixture.New(t, Interpreters())
	forEachSettlementCase(t, func(t *testing.T, mode string, reference predicateref.PredicateRef, tc reopenedSettlementCase) {
		sealed, err := registry.Resolve(reference)
		if err != nil {
			t.Fatal(err)
		}
		lines := append(closedInteractiveTrace(mode), tc.tail...)
		interpretation, answer := evaluateInteractiveTrace(t, sealed, lines)
		if !tc.settled {
			if interpretation.Verdict != task.VerdictRejected || answer != "" {
				t.Fatalf("unsettled trace published: %+v answer=%q", interpretation, answer)
			}
			return
		}
		// Only the projecting revisions frame the accepted follow-up answer.
		wantAnswer := clstreamfixture.TracePrincipalText
		if reference.Equal(clcontract.InteractionReference(mode)) || reference.Equal(clcontract.AuthenticationInteractionReference(mode)) {
			wantAnswer = expectedResponses(t, lines)
		}
		if interpretation.Verdict != task.VerdictCommitted || answer != wantAnswer {
			t.Fatalf("settled trace rejected or published the wrong answer: %+v answer=%q", interpretation, answer)
		}
		if interpretation.Session == nil || *interpretation.Session != (tasksession.SessionIdentity{Provider: clcontract.Provider, ConversationID: clsessionfixture.UUID}) {
			t.Fatalf("session=%+v", interpretation.Session)
		}
	})
}

// TestStrictLiveInteractiveCompleteRequiresCurrentSettlementAfterClosure binds
// each live protocol to the completion policy its exact reference selects.
func TestStrictLiveInteractiveCompleteRequiresCurrentSettlementAfterClosure(t *testing.T) {
	forEachSettlementCase(t, func(t *testing.T, mode string, reference predicateref.PredicateRef, tc reopenedSettlementCase) {
		p := liveInteractionWithPolicy(t, mode, clpolicyversion.Interaction(mode, reference))
		var closure exectransport.InteractionUpdate
		for _, line := range closedInteractiveTrace(mode) {
			closure = receiveClaudeRecord(t, p, line)
		}
		if !closure.Done {
			t.Fatal("closed trace did not close input")
		}
		if err := p.Complete(); err != nil {
			t.Fatalf("closed trace did not complete: %v", err)
		}
		for _, line := range tc.tail {
			receiveClaudeRecord(t, p, line)
		}
		err := p.Complete()
		if tc.settled && err != nil {
			t.Fatalf("settled trace failed: %v", err)
		}
		if !tc.settled && !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("unsettled trace completed: %v", err)
		}
	})
}
