package stream

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clregistryfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/registryfixture"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// eofExpectation is the end-of-stream outcome of one interactive revision for
// one stream: the sealed verdict and whether live Complete() faults.
type eofExpectation struct {
	sealed    string
	liveFault bool
}

// eofRevisionCase is one stream that follows a validly closed invocation, with
// the expectation of each attributed interactive revision. The unscoped column
// is the executed verdict of the frozen interactive-v4 at its original
// admission; the strict column is the end-of-stream settlement rule shared by
// the retained interactive-v5 and the current interactive-v6.
type eofRevisionCase struct {
	name     string
	tail     []string
	unscoped eofExpectation
	strict   eofExpectation
}

// eofRevisionCases covers evidence after input closure. Interactive-v4 checked
// only its sticky closure and reducer at end of stream, so a settled cycle
// with the session still running commits; a repeated init without its result
// is accepted live but rejected by the sealed reducer. Interactive-v5 and v6
// also require the current idle, agent, question, cycle, and batch settlement.
func eofRevisionCases(mode string) []eofRevisionCase {
	follow := reopenedFollowUp(mode)
	with := func(prefix []string, suffix ...string) []string {
		return append(append(append([]string{}, prefix...), follow...), suffix...)
	}
	committed := eofExpectation{sealed: task.VerdictCommitted}
	rejected := eofExpectation{sealed: task.VerdictRejected}
	faulted := eofExpectation{sealed: task.VerdictRejected, liveFault: true}
	return []eofRevisionCase{
		{"completed cycle, session running at EOF", with([]string{interactiveRunning}), committed, faulted},
		{"completed cycle, then idle", with([]string{interactiveRunning}, interactiveIdle), committed, committed},
		{"completed cycle, action required at EOF", with([]string{interactiveRunning}, interactiveRequiresAction), committed, faulted},
		{"agent settled before cycle, then idle", with([]string{interactiveRunning, interactiveAgent, interactiveSettled}, interactiveIdle), committed, committed},
		{"agent unsettled after cycle, then idle", with([]string{interactiveRunning, interactiveAgent}, interactiveIdle), committed, faulted},
		{"session running at EOF", []string{interactiveRunning}, committed, faulted},
		{"repeated init without its result", []string{interactiveInitLine(mode)}, rejected, faulted},
		{"cycle opened and never answered", []string{interactiveRunning, interactiveInitLine(mode), interactiveAssistant("neutral"), interactiveIdle}, rejected, faulted},
	}
}

// completeAfter feeds lines to a live protocol built by the profile and
// returns Complete(). The closed prefix must complete before the tail.
func completeAfter(t *testing.T, profile providerprofile.PreparedProfile, mode string, tail []string) error {
	t.Helper()
	protocol, err := profile.Interaction(tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	live, ok := protocol.(*claudeInteraction)
	if !ok {
		t.Fatal("wrong live protocol")
	}
	for _, line := range closedInteractiveTrace(mode) {
		receiveClaudeRecord(t, live, line)
	}
	if err = live.Complete(); err != nil {
		t.Fatalf("%s closed trace did not complete: %v", profile.Plan.Predicate.Version, err)
	}
	for _, line := range tail {
		receiveClaudeRecord(t, live, line)
	}
	return live.Complete()
}

// eofRevision is one interactive revision under test, reached the way the
// runtime reaches it: sealed replay through exact registry resolution and live
// evaluation through the reconstructed PreparedProfile.Interaction.
type eofRevision struct {
	label   string
	mode    string
	sealed  predicate.Interpreter
	profile providerprofile.PreparedProfile
}

func newEOFRevision(t *testing.T, interactiveProfileFor func(*testing.T, string, predicateref.PredicateRef) providerprofile.PreparedProfile, label, mode string, reference predicateref.PredicateRef) eofRevision {
	t.Helper()
	sealed, err := clregistryfixture.New(t, Interpreters()).Resolve(reference)
	if err != nil {
		t.Fatal(err)
	}
	return eofRevision{label: label, mode: mode, sealed: sealed, profile: interactiveProfileFor(t, mode, reference)}
}

// require checks the revision's sealed verdict, published answer, and live
// Complete() against want for the stream that follows the closed invocation.
func (r eofRevision) require(t *testing.T, tail []string, want eofExpectation) {
	t.Helper()
	lines := append(closedInteractiveTrace(r.mode), tail...)
	got, answer := evaluateInteractiveTrace(t, r.sealed, lines)
	// Only the projecting revisions frame accepted follow-up answers; the
	// others publish the principal alone.
	wantAnswer := ""
	if want.sealed == task.VerdictCommitted {
		wantAnswer = clstreamfixture.TracePrincipalText
		if reference := r.sealed.Reference(); reference.Equal(clcontract.InteractionReference(r.mode)) || reference.Equal(clcontract.AuthenticationInteractionReference(r.mode)) {
			wantAnswer = expectedResponses(t, lines)
		}
	}
	if got.Verdict != want.sealed || answer != wantAnswer {
		t.Fatalf("%s sealed=%+v answer=%q want %s", r.label, got, answer, want.sealed)
	}
	err := completeAfter(t, r.profile, r.mode, tail)
	if want.liveFault && !errors.Is(err, task.ErrEvidenceFault) || !want.liveFault && err != nil {
		t.Fatalf("%s live Complete=%v want fault=%v", r.label, err, want.liveFault)
	}
}

func RequireSettlement(t *testing.T, mode string, interactiveProfileFor func(*testing.T, string, predicateref.PredicateRef) providerprofile.PreparedProfile) {
	t.Helper()
	unscoped := newEOFRevision(t, interactiveProfileFor, "interactive-v4", mode, clcontract.UnscopedInteractionReference(mode))
	strict := []eofRevision{
		newEOFRevision(t, interactiveProfileFor, "interactive-v5", mode, clcontract.ScopedInteractionReference(mode)),
		newEOFRevision(t, interactiveProfileFor, "interactive-v6", mode, clcontract.AdvisoryInteractionReference(mode)),
		newEOFRevision(t, interactiveProfileFor, "interactive-v8", mode, clcontract.AuthenticationInteractionReference(mode)),
		newEOFRevision(t, interactiveProfileFor, "interactive-v9", mode, clcontract.InteractionReference(mode)),
	}
	for _, tc := range eofRevisionCases(mode) {
		t.Run(mode+"/"+tc.name, func(t *testing.T) {
			unscoped.require(t, tc.tail, tc.unscoped)
			for _, revision := range strict {
				revision.require(t, tc.tail, tc.strict)
			}
		})
	}
}
