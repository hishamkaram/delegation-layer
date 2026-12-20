package closure

import (
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	closurecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/closure"
)

// CheckpointQualified is the strict checkpoint success predicate. Only
// a registered native closure observed the worker's exact Wait; recovered,
// legacy, unregistered and unlaunched closures never qualify a new success,
// whatever termination or worker hashes they carry. That Wait must also be the
// bound successful exit, so a tampered or stale result file cannot pair with
// an unbound or failed worker.
func CheckpointQualified(proof guardianclosure.ClosureProof) bool {
	return proof.Kind() == lifetimeclosure.LifetimeClosureRegisteredNative && proof.WorkerWaitAdmitsSuccess()
}

// LaunchedNothing reports a closure whose worker never ran, so no
// helper result beside it can be the helper's own outcome.
func LaunchedNothing(proof guardianclosure.ClosureProof) bool {
	return proof.UnlaunchedSHA256() != "" || proof.Kind() == lifetimeclosure.LifetimeClosureUnregisteredRecovered
}

// AdmitsSuccess refuses a succeeded result beside a closure
// that launched nothing, or from a registered native closure whose observed
// worker Wait does not admit success. Other closure kinds carry no new Wait
// observation and keep their existing rules.
func AdmitsSuccess(proof guardianclosure.ClosureProof) bool {
	if LaunchedNothing(proof) {
		return false
	}
	return proof.Kind() != lifetimeclosure.LifetimeClosureRegisteredNative || proof.WorkerWaitAdmitsSuccess()
}

// ReceiptEvidence is the canonical receipt encoding of a closure: only
// the recovery kinds without a native worker wait name their kind.
func ReceiptEvidence(proof guardianclosure.ClosureProof) closurecontract.ClosureEvidence {
	closure := closurecontract.ClosureEvidence{TerminationSHA256: proof.TerminationSHA256(), WorkerWaitSHA256: proof.WorkerWaitSHA256(), UnlaunchedSHA256: proof.UnlaunchedSHA256()}
	if proof.Kind() == lifetimeclosure.LifetimeClosureUnregisteredRecovered || proof.Kind() == lifetimeclosure.LifetimeClosureLegacyPreviousBoot {
		closure.Kind = proof.Kind()
	}
	return closure
}
