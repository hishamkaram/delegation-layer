package closure

import (
	"errors"

	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
)

// ErrProofPending means the observed records do not yet prove lifetime closure.
var ErrProofPending = errors.New("lifetime closure proof is pending")

// ClosureProof is an immutable projection of validated lifetime records.
// The journal owns the records; lifetimeclosure.ResolveLifetimeClosure owns their meaning.
type ClosureProof struct {
	closureKind       lifetimeclosure.LifetimeClosureKind
	terminationSHA256 string
	terminationCause  string
	workerWaitSHA256  string
	unlaunchedSHA256  string
	// waitAdmitsSuccess is lifetimerecord.LifetimeWorkerWaitAdmitsSuccess of the
	// validated Wait winner that this proof resolved.
	waitAdmitsSuccess bool
}

func (p ClosureProof) Kind() lifetimeclosure.LifetimeClosureKind { return p.closureKind }

func (p ClosureProof) TerminationSHA256() string { return p.terminationSHA256 }

// TerminationCause is the validated termination record's cause, or empty when
// the closure has no termination record.
func (p ClosureProof) TerminationCause() string { return p.terminationCause }

func (p ClosureProof) WorkerWaitSHA256() string { return p.workerWaitSHA256 }

func (p ClosureProof) UnlaunchedSHA256() string { return p.unlaunchedSHA256 }

// WorkerWaitAdmitsSuccess reports whether the resolved Wait is the bound,
// successful exit of the recorded worker.
func (p ClosureProof) WorkerWaitAdmitsSuccess() bool { return p.waitAdmitsSuccess }

// Closed accepts the canonical resolver's dispositions or an unlaunched fence.
// Requiring every native hash would reject valid recovery dispositions.
func (p ClosureProof) Closed() bool {
	return (lifetimeclosure.LifetimeClosure{Kind: p.closureKind}).Closed() || p.unlaunchedSHA256 != ""
}
