package recoveryfixture

import (
	"io"
	"sync/atomic"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

type Interpreter struct {
	ref         predicateref.PredicateRef
	calls       atomic.Int32
	answer      string
	diagnostics []outputdiagnostic.OutputDiagnostic
}

func (i *Interpreter) Reference() predicateref.PredicateRef { return i.ref }
func (i *Interpreter) Target() predicateref.PredicateRef    { return i.ref }
func (i *Interpreter) CanRecover(source predicateref.PredicateRef) bool {
	return source.Equal(predicateref.FixturePredicateRef())
}

func (i *Interpreter) Evaluate(predicate.Input, predicate.Evidence, io.Writer) (taskinterpretation.Interpretation, error) {
	return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: "source refusal", Diagnostics: outputdiagnostic.CloneOutputDiagnostics(i.diagnostics)}, nil
}

func (i *Interpreter) Recover(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	i.calls.Add(1)
	if !input.Seal.Predicate.Equal(predicateref.FixturePredicateRef()) {
		return taskinterpretation.Interpretation{}, taskfault.ErrIdentityMismatch
	}
	if err := raw.Read(predicate.Stdout, func(reader io.Reader) error { _, err := io.Copy(io.Discard, reader); return err }); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if _, err := io.WriteString(out, i.answer); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	return taskinterpretation.Interpretation{Verdict: task.VerdictCommitted}, nil
}

func New(ref predicateref.PredicateRef, answer string, diagnostics []outputdiagnostic.OutputDiagnostic) *Interpreter {
	return &Interpreter{ref: ref, answer: answer, diagnostics: diagnostics}
}
func (i *Interpreter) Calls() int32 { return i.calls.Load() }
