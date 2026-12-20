package evidencefixture

import (
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func Input(stdout []byte, reference predicateref.PredicateRef) predicate.Input {
	return predicate.Input{Seal: Seal(stdout, reference), ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}
}
