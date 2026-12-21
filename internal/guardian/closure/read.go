package closure

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// ClosureRecords supplies validated lifetime records from any journal family.
type ClosureRecords interface {
	lifetimeread.Reader
}

// DurableClosureRecords can also prove the records a closure rests on durable.
type DurableClosureRecords interface {
	ClosureRecords
	LoadDurableLifetimeEvidenceContext(context.Context, lifetimeread.LifetimeEvidenceAccept) (taskdir.Durable[lifetimeclosure.LifetimeEvidence], error)
}

// DurableClosureProof is a closed closure whose records were proven durable.
// A caller that commits a durable change on closure takes this type; the
// passive ClosureProof cannot stand in for it. The zero value fails closed.
type DurableClosureProof struct {
	proof  ClosureProof
	proven bool
}

// Proof returns the proven closure, or ErrInvalidPermit for a zero value.
func (p DurableClosureProof) Proof() (ClosureProof, error) {
	if !p.proven {
		return ClosureProof{}, fmt.Errorf("%w: closure durability was not proven", task.ErrInvalidPermit)
	}
	return p.proof, nil
}

// AuxiliaryClosureRecords also supplies the create-once unlaunched fence.
type AuxiliaryClosureRecords interface {
	ClosureRecords
	ReadLifetimeUnlaunchedContext(context.Context) (*lifetimerecord.LifetimeUnlaunchedRecord, error)
}

// ReadClosureProof observes existing records without acquiring recovery authority.
func ReadClosureProof(ctx context.Context, records ClosureRecords) (ClosureProof, error) {
	evidence, err := lifetimeread.LoadEvidence(ctx, records)
	if err != nil {
		return ClosureProof{}, err
	}
	return closedProof(evidence)
}

// closedProof is the one projection of resolved evidence into a closed proof.
func closedProof(evidence lifetimeclosure.LifetimeEvidence) (ClosureProof, error) {
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil {
		return ClosureProof{}, err
	}
	if !closure.Closed() {
		return ClosureProof{}, ErrProofPending
	}
	proof := ClosureProof{closureKind: closure.Kind}
	if evidence.Termination != nil {
		data, marshalErr := controlrecord.MarshalCanonical(evidence.Termination)
		if marshalErr != nil {
			return proof, marshalErr
		}
		proof.terminationSHA256 = taskdigest.ComputeSHA256(data)
		proof.terminationCause = evidence.Termination.Cause
	}
	if evidence.WorkerWait != nil {
		data, marshalErr := controlrecord.MarshalCanonical(evidence.WorkerWait)
		if marshalErr != nil {
			return proof, marshalErr
		}
		proof.workerWaitSHA256 = taskdigest.ComputeSHA256(data)
		proof.waitAdmitsSuccess = lifetimerecord.LifetimeWorkerWaitAdmitsSuccess(evidence.WorkerWait)
	}
	return proof, nil
}

// ReadDurableClosureProof proves a closed closure for a caller that commits a
// durable change on it. A record visible before its directory barrier could
// still vanish in a crash and leave that change without its closure, so the
// proof is built only from records the store proved durable. The records are
// read once; a closure still pending is refused before any barrier. Passive
// observation keeps ReadClosureProof.
func ReadDurableClosureProof(ctx context.Context, records DurableClosureRecords) (DurableClosureProof, error) {
	durable, err := records.LoadDurableLifetimeEvidenceContext(ctx, requireClosed)
	if err != nil {
		return DurableClosureProof{}, err
	}
	evidence, err := durable.Require()
	if err != nil {
		return DurableClosureProof{}, err
	}
	proof, err := closedProof(evidence)
	if err != nil {
		return DurableClosureProof{}, err
	}
	return DurableClosureProof{proof: proof, proven: true}, nil
}

func requireClosed(evidence lifetimeclosure.LifetimeEvidence) error {
	_, err := closedProof(evidence)
	return err
}

// ReadAuxiliaryClosureProof also accepts an existing unlaunched fence. It never
// creates that fence or changes the operation's lifetime records. Native
// evidence is resolved first; a closed native proof also requires the fence to
// be absent, so a fence beside a closed native lifetime is reported as the
// contradiction it is instead of being hidden behind the native proof.
func ReadAuxiliaryClosureProof(ctx context.Context, operation AuxiliaryClosureRecords) (ClosureProof, error) {
	proof, err := ReadClosureProof(ctx, operation)
	if err != nil && !ProofPendingOnly(err) {
		return ClosureProof{}, err
	}
	fenced, err := resolveUnlaunchedFence(ctx, operation, err == nil)
	if err != nil {
		return ClosureProof{}, err
	}
	if fenced != nil {
		return *fenced, nil
	}
	return proof, nil
}

// DurableAuxiliaryClosureRecords proves native lifetime records durable and
// also supplies the create-once unlaunched fence.
type DurableAuxiliaryClosureRecords interface {
	DurableClosureRecords
	ReadLifetimeUnlaunchedContext(context.Context) (*lifetimerecord.LifetimeUnlaunchedRecord, error)
}

// ReadDurableAuxiliaryClosureProof is ReadAuxiliaryClosureProof for a caller
// that commits a durable change on the closure. The native closure comes from
// ReadDurableClosureProof, so a report handle is refused and a closed native
// lifetime is proven before it is used. The fence is read through the same
// acting handle, whose control reads prove the record they return.
func ReadDurableAuxiliaryClosureProof(ctx context.Context, records DurableAuxiliaryClosureRecords) (DurableClosureProof, error) {
	durable, err := ReadDurableClosureProof(ctx, records)
	if err != nil && !ProofPendingOnly(err) {
		return DurableClosureProof{}, err
	}
	fenced, err := resolveUnlaunchedFence(ctx, records, err == nil)
	if err != nil {
		return DurableClosureProof{}, err
	}
	if fenced != nil {
		return DurableClosureProof{proof: *fenced, proven: true}, nil
	}
	return durable, nil
}

// resolveUnlaunchedFence is the one auxiliary decision over a resolved native
// closure. A closed native lifetime requires the fence to be absent and keeps
// its own proof (nil); a pending one is closed only by a present fence, whose
// proof is returned; with neither the closure is still pending.
func resolveUnlaunchedFence(ctx context.Context, records AuxiliaryClosureRecords, nativeClosed bool) (*ClosureProof, error) {
	fence, err := records.ReadLifetimeUnlaunchedContext(ctx)
	absent := task.RecordAbsent(err)
	if err != nil && !absent {
		return nil, err
	}
	if nativeClosed {
		if !absent {
			return nil, fmt.Errorf("%w: unlaunched fence beside a closed native lifetime", task.ErrEvidenceFault)
		}
		return nil, nil
	}
	if absent {
		return nil, ErrProofPending
	}
	data, err := controlrecord.MarshalCanonical(fence)
	if err != nil {
		return nil, err
	}
	return &ClosureProof{unlaunchedSHA256: taskdigest.ComputeSHA256(data)}, nil
}

// ProofPendingOnly reports whether err says only that the closure is still
// pending: every leaf cause is ErrProofPending. A pending verdict joined with
// any other cause, such as a failed proof or a failed unlock of the
// transaction that read it, is that fault and never a pending closure.
func ProofPendingOnly(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, ErrProofPending) })
}
