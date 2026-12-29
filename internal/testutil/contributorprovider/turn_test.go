package contributorprovider

import (
	"bytes"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/testutil/contributorprovider/protocol"
)

func severalEnvelope(t *testing.T, list ...protocol.Answer) []byte {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(protocol.SeveralEnvelope{Protocol: protocol.SeveralProtocol, TaskID: testTaskID, SessionID: freshSession(testTaskID), Status: "complete", Answers: list})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func evaluateTurn(t *testing.T, interpreter predicate.Interpreter, stdout, artifact []byte) (taskinterpretation.Interpretation, string) {
	t.Helper()
	seal := validSeal(t, stdout, nil, artifact, artifact != nil)
	seal.Predicate = interpreter.Reference()
	var out bytes.Buffer
	got, err := interpreter.Evaluate(predicate.Input{Seal: seal}, newTestEvidence(stdout, nil, artifact, true), &out)
	if err != nil {
		t.Fatal(err)
	}
	return got, out.String()
}

func TestSeveralAnswersKeepOrderOriginAndEmptyText(t *testing.T) {
	stdout := severalEnvelope(t, protocol.Answer{Origin: "caller", Text: "first"}, protocol.Answer{Origin: "task-notification", Text: ""}, protocol.Answer{Origin: "guidance", Text: "last\n"})
	want := "[delegate responses v1]\n" +
		"[delegate response result_index=0 origin=caller bytes=5]\nfirst\n" +
		"[delegate response result_index=1 origin=task-notification bytes=0]\n\n" +
		"[delegate response result_index=2 origin=guidance bytes=5]\nlast\n\n"
	got, result := evaluateTurn(t, NewInterpreter(), stdout, nil)
	if got.Verdict != task.VerdictCommitted || got.Session == nil || result != want {
		t.Fatalf("interpretation=%+v result=%q", got, result)
	}
}

func TestSeveralAnswersRejectInvalidTurns(t *testing.T) {
	first := protocol.Answer{Origin: "caller", Text: "first"}
	valid := severalEnvelope(t, first, protocol.Answer{Origin: "guidance", Text: "second"})
	for _, tc := range []struct {
		name     string
		stdout   []byte
		artifact []byte
		want     string
	}{
		{"no answers", severalEnvelope(t), nil, refusalMalformed},
		// One empty answer would be an empty result, which no task can publish.
		{"one answer", severalEnvelope(t, protocol.Answer{Origin: "caller", Text: ""}), nil, refusalMalformed},
		{"unknown origin", severalEnvelope(t, first, protocol.Answer{Origin: "someone", Text: "x"}), nil, refusalMalformed},
		{"unexpected artifact", valid, []byte("first"), refusalOutputConflict},
		{"wrong protocol", bytes.Replace(valid, []byte("proof/v2"), []byte("proof/v3"), 1), nil, refusalMalformed},
	} {
		got, result := evaluateTurn(t, NewInterpreter(), tc.stdout, tc.artifact)
		if got.Verdict != task.VerdictRejected || got.Refusal != tc.want || result != "" {
			t.Fatalf("%s: interpretation=%+v result=%q", tc.name, got, result)
		}
	}
}

func TestFrozenRevisionReplaysOnlyItsOwnProtocol(t *testing.T) {
	const recorded = "1ccc023f21481f26990143a53403d611b5b6e7ab0701e8093563e987d032cf72"
	if ref := FrozenReference(); ref.Version != "1" || ref.SHA256 != recorded {
		t.Fatalf("recorded tasks no longer resolve: %+v", ref)
	}
	registry, err := predicate.New(Registration().Interpreters...)
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := registry.Resolve(FrozenReference())
	if err != nil {
		t.Fatal(err)
	}
	single := marshalEnvelope(t, Envelope{Protocol: Protocol, TaskID: testTaskID, SessionID: freshSession(testTaskID), Status: "complete", Answer: "recorded"})
	if got, result := evaluateTurn(t, frozen, single, nil); got.Verdict != task.VerdictCommitted || result != "recorded" {
		t.Fatalf("recorded replay changed: %+v %q", got, result)
	}
	several := severalEnvelope(t, protocol.Answer{Origin: "caller", Text: "a"}, protocol.Answer{Origin: "guidance", Text: "b"})
	if got, result := evaluateTurn(t, frozen, several, nil); got.Refusal != refusalMalformed || result != "" {
		t.Fatalf("version 1 accepted a later protocol: %+v %q", got, result)
	}
}
