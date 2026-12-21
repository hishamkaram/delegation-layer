package preflightcase

import (
	"io"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

type rejectingInterpreter struct{ reference predicateref.PredicateRef }

func (i rejectingInterpreter) Reference() predicateref.PredicateRef { return i.reference }

func (rejectingInterpreter) Evaluate(predicate.Input, predicate.Evidence, io.Writer) (taskinterpretation.Interpretation, error) {
	return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: "test"}, nil
}

func Reject(ref predicateref.PredicateRef) predicate.Interpreter {
	return rejectingInterpreter{reference: ref}
}
