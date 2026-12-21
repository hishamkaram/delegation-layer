package evidencefixture

import (
	"bytes"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
)

func Evaluate(t *testing.T, interpreter predicate.Interpreter, stdout []byte) Result {
	t.Helper()
	var answer bytes.Buffer
	interpretation, err := interpreter.Evaluate(
		predicate.Input{Seal: Seal(interpreter.Reference(), stdout, nil)}, Evidence{Stdout: stdout}, &answer,
	)
	if err != nil {
		t.Fatalf("Evaluate returned an error: %v", err)
	}
	return Result{Interpretation: interpretation, Answer: answer.String()}
}
