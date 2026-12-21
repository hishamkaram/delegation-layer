package printstream

import (
	"bytes"
	"testing"

	printcontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/contract"
	printfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/fixture"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func TestPrettyEnvelopeWhitespaceIsAcceptedButSurrogateWhitespaceIsNot(t *testing.T) {
	stdout := []byte("{\n" +
		"  \"status\" \t : \n \"SUCCESS\" ,\n" +
		"  \"conversation_id\" \n : \n \"" + agyfixture.Conversation + "\" ,\n" +
		"  \"response\" \n : \n \"answer \\ud83d\\ude00\" ,\n" +
		"  \"duration_seconds\" \n : \n 1.5 ,\n" +
		"  \"num_turns\" \n : \n 2 ,\n" +
		"  \"usage\" \n : {\n" +
		"    \"input_tokens\" \n : \n 1 ,\n" +
		"    \"output_tokens\" \n : \n 2\n" +
		"  }\n" +
		"}\n")
	interp, answer, stdoutReader, stderrReader, err := evaluateAntigravity(t, stdout, nil, nil, tasksession.SessionExpectation{}, nil, 1)
	if err != nil || interp.Verdict != task.VerdictCommitted || string(answer) != "answer 😀" {
		t.Fatalf("pretty envelope interpretation=%+v answer=%q err=%v", interp, answer, err)
	}
	assertReadersDrained(t, stdoutReader, stderrReader, len(stdout), 0)

	withWhitespaceInSurrogate := bytes.Replace(stdout, []byte(`\ud83d\ude00`), []byte(`\ud83d \ude00`), 1)
	interp, _, stdoutReader, stderrReader, err = evaluateAntigravity(t, withWhitespaceInSurrogate, nil, nil, tasksession.SessionExpectation{}, nil, 1)
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalInvalidOutput {
		t.Fatalf("surrogate whitespace interpretation=%+v err=%v", interp, err)
	}
	assertReadersDrained(t, stdoutReader, stderrReader, len(withWhitespaceInSurrogate), 0)
}

func TestDurationRejectsNegativeUnderflowAndAllowsSignedZero(t *testing.T) {
	underflow := printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), `,"duration_seconds":-1e-999`)
	interp, _, _, _, err := evaluateAntigravity(t, underflow, nil, nil, tasksession.SessionExpectation{}, nil, 1)
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalInvalidOutput {
		t.Fatalf("negative underflow interpretation=%+v err=%v", interp, err)
	}

	for _, zero := range []string{"-0", "-0.0", "-0e-999"} {
		t.Run(zero, func(t *testing.T) {
			stdout := printfixture.WithResponse(agyfixture.Conversation, printcontract.StatusSuccess, []byte(`"answer"`), `,"duration_seconds":`+zero)
			interp, answer, _, _, err := evaluateAntigravity(t, stdout, nil, nil, tasksession.SessionExpectation{}, nil, 1)
			if err != nil || interp.Verdict != task.VerdictCommitted || string(answer) != "answer" {
				t.Fatalf("signed zero interpretation=%+v answer=%q err=%v", interp, answer, err)
			}
		})
	}
}
