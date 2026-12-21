package predicate

import (
	"io"

	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/sealpredicate"
)

type fixtureV1 struct{}

func FixtureV1() Interpreter                           { return fixtureV1{} }
func (fixtureV1) Reference() predicateref.PredicateRef { return predicateref.FixturePredicateRef() }
func (fixtureV1) Evaluate(input Input, raw Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	decision, err := sealpredicate.EvaluateRegisteredPredicate(predicateref.FixturePredicateRef(), &input.Seal)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	result := taskinterpretation.Interpretation{Verdict: decision.Verdict, Refusal: string(decision.PayloadContent)}
	if decision.RawPath != "" {
		err = raw.Read(Stdout, func(r io.Reader) error { _, e := io.Copy(out, r); return e })
	}
	return result, err
}
