package acp

import (
	"errors"
	"slices"
	"strings"
	"testing"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// Sealed tasks name these digests, so a change needs a new contract version.
func TestContractDigestsArePinned(t *testing.T) {
	for mode, want := range map[string]string{
		readOnly: "32e5a0e20300b9e2bb80aac4dc10cf88ddfb6998802f20d68d9bb54144cbd56e",
		write:    "1fefa4e2e08367e2c2e451ae177f4c2240753edd1537cf9e2767134fcf1d1f34",
	} {
		reference := NewInterpreter(mode).Reference()
		if reference.SHA256 != want || reference.Version != "acp-interactive-v1" || reference.Adapter != agycontract.Provider || reference.Mode != mode {
			t.Errorf("%s reference = %+v", mode, reference)
		}
	}
	if reference := Reference("other"); reference.SHA256 != "" {
		t.Errorf("unknown mode has a contract: %+v", reference)
	}
}

// A run that stops anywhere before its last answer never has a result.
func TestEveryTruncatedConversationIsRejected(t *testing.T) {
	for _, name := range []string{"guidance/while_answering", "guidance/twice", "guidance/during_command", "guidance/refused", "question/by_value"} {
		steps := recorded(t, name)
		for length := range steps {
			kind := ordinary(write)
			c := kind.play(t, steps[:length])
			if c.done >= 0 || c.complete == nil {
				t.Fatalf("%s cut to %d steps ended at %d with %v", name, length, c.done, c.complete)
			}
			if got := kind.interpret(t, c); got.Verdict != task.VerdictRejected {
				t.Fatalf("%s cut to %d steps = %+v", name, length, got.Interpretation)
			}
		}
	}
}

func TestAnswerText(t *testing.T) {
	const guided = "[delegate responses v1]\n[delegate response result_index=0 origin=caller bytes=3]\nONE\n[delegate response result_index=1 origin=guidance bytes=3]\nTWO\n"
	steer := "delegate-steer-" + firstSteer
	steered := func(before, after []string) []step {
		return slices.Concat(begun(before...), []step{{Steer: firstSteer}}, agy(answered(briefID)), agy(after...), agy(answered(steer)))
	}
	unnamed := strings.Replace(chunk("x", "ONE"), `,"messageId":"x"`, "", 1)
	for name, test := range map[string]struct {
		steps []step
		want  string
	}{
		"text is kept byte-exact":                 {begun(chunk("step-1", "  a\n"), chunk("step-1", "\tb \n\n"), answered(briefID)), "  a\n\tb \n\n"},
		"text before a tool belongs, as in print": {begun(chunk("step-1", "Looking."), chunk("step-3", "\n\nDone."), answered(briefID)), "Looking.\n\nDone."},
		"a message without an ID":                 {begun(unnamed, answered(briefID)), "ONE"},
		"an open message stays in its section":    {steered([]string{chunk("step-1", "O")}, []string{chunk("step-1", "NE"), chunk("step-3", "TWO")}), guided},
		"no text before guidance":                 {steered(nil, []string{chunk("step-1", "TWO")}), "TWO"},
		"blank text before guidance":              {steered([]string{chunk("step-1", " \n")}, []string{chunk("step-3", "TWO")}), "TWO"},
		"no text after guidance":                  {steered([]string{chunk("step-1", "ONE")}, nil), "ONE"},
		"an answer that quotes a failure":         {begun(chunk("step-1", "It said:\n⚠ agent executor error: boom\n"), answered(briefID)), "It said:\n⚠ agent executor error: boom\n"},
		"a later answer that starts with the sign": {
			begun(chunk("step-1", "Look."), chunk("step-3", "\n\n⚠ Careful.\n"), answered(briefID)), "Look.\n\n⚠ Careful.\n",
		},
		"a failure notice before a later answer": {begun(chunk("step-1", "\n⚠ retried\n"), chunk("step-3", "\n\nDone."), answered(briefID)), "\n⚠ retried\n\n\nDone."},
	} {
		t.Run(name, func(t *testing.T) {
			kind := ordinary(write)
			c := kind.play(t, test.steps)
			if c.fault != nil || c.complete != nil {
				t.Fatalf("fault %v, complete %v", c.fault, c.complete)
			}
			kind.interpret(t, c).requireAnswer(t, test.want)
		})
	}
}

func TestSealDecidesAfterTheConversation(t *testing.T) {
	kind := ordinary(write)
	whole := kind.play(t, begun(chunk("step-1", "hi"), answered(briefID)))
	other := tasksession.SessionIdentity{Provider: agycontract.Provider, ConversationID: "00000000-0000-4000-8000-000000000000"}
	for name, test := range map[string]struct {
		edit          func(*predicate.Input)
		refusal, code string
	}{
		"exit code":  {func(input *predicate.Input) { input.Seal.ExitCode = 3 }, "provider-failed: exit_code=3", "provider_failed"},
		"seal error": {func(input *predicate.Input) { input.Seal.Error = "timed out" }, "provider-failed: seal_error", "provider_failed"},
		"record fault": {func(input *predicate.Input) {
			input.Seal.Error = "interactive protocol did not complete: delegate could not use its interaction record: lock acquisition busy"
		}, "provider-failed: seal_error", "interaction_record_failed"},
		"another conversation": {func(input *predicate.Input) { input.RecordedSession = &other }, "identity-mismatch", "identity_mismatch"},
	} {
		t.Run(name, func(t *testing.T) {
			kind.interpret(t, whole, test.edit).requireRefusal(t, test.refusal, test.code)
		})
	}
	// The live run stopped reading at the last answer, so what follows it is no fault.
	late := whole
	late.stdout = append(slices.Clone(whole.stdout), []byte(chunk("step-9", "late")+"\nnot json\n")...)
	kind.interpret(t, late).requireAnswer(t, "hi")
}

func TestUsageComesFromTheLastAnswer(t *testing.T) {
	kind := ordinary(write)
	first := strings.Replace(answered(briefID), `"inputTokens":3`, `"inputTokens":100`, 1)
	c := kind.play(t, slices.Concat(begun(chunk("step-1", "ONE")), []step{{Steer: firstSteer}}, agy(first, chunk("step-3", "TWO"), answered("delegate-steer-"+firstSteer))))
	usage := kind.interpret(t, c).Usage
	if len(usage) != 1 || usage[0].InputTokens == nil || *usage[0].InputTokens != 3 || usage[0].Scope != "unknown" {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestInterpreterRefusesAnotherContract(t *testing.T) {
	kind := ordinary(write)
	c := kind.play(t, begun(chunk("step-1", "hi"), answered(briefID)))
	input := predicate.Input{Seal: agyfixture.Seal(Reference(readOnly), c.stdout), RequestedConfig: kind.config}
	if _, err := NewInterpreter(write).Evaluate(input, evidence(c.stdout), &strings.Builder{}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("another contract = %v", err)
	}
}

// Once input is closed no answer can reach a request, so waiting is useless.
func TestRequestAfterInputClosed(t *testing.T) {
	c := conversation{}
	observer, ok := ordinary(write).protocol(t, &c).(exectransport.ClosingObserver)
	if !ok {
		t.Fatal("the protocol does not observe a closing run")
	}
	for line, want := range map[string]exectransport.Progress{
		`{"jsonrpc":"2.0","id":"1","method":"elicitation/create","params":{}}`: exectransport.ProgressBlocked,
		chunk("step-1", "more"): exectransport.ProgressUnchanged,
		answered(briefID):       exectransport.ProgressUnchanged,
		`nope`:                  exectransport.ProgressUnchanged,
	} {
		if got := observer.ObserveClosing(providerjson.Value{Reader: strings.NewReader(line), End: int64(len(line))}); got != want {
			t.Errorf("%s = %v, want %v", line, got, want)
		}
	}
}
