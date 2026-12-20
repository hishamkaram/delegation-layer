package journalproof

// Reads tracks the positive reads covered by a transaction’s proofs.
// The transaction holds its own mutex when accessing Reads. A barrier
// runs outside that mutex between Pending and Acknowledge.
type Reads struct {
	// verified counts the positive reads this transaction has made: each
	// record it read or checked. A listing is counted when a refusal, a
	// write or an explicit proof may rest on it.
	// proven is the count the last successful barrier covered. Each proof
	// records only the count it read before its own barrier, so a
	// concurrent helper never reports another's unfinished proof as its own.
	verified uint64
	proven   uint64
	// failed is the first failed proof. A later barrier cannot prove what
	// that one left uncertain, so every later proof returns it; a retry
	// needs a fresh transaction.
	failed error
	// listed marks a non-empty listing not yet counted. A crash can still
	// remove a listed link, so CountListing counts it before anything rests
	// on it; an observation that only returns is not charged a barrier.
	listed bool
}

func (reads *Reads) SawListing() { reads.listed = true }

func (reads *Reads) CountListing() {
	if reads.listed {
		reads.listed = false
		reads.verified++
	}
}

func (reads *Reads) CountRecord() { reads.verified++ }

// Pending identifies the reads the next barrier would cover. The first
// failure takes precedence over the need for any later barrier.
func (reads *Reads) Pending() (verified uint64, needed bool, failed error) {
	return reads.verified, reads.failed == nil && reads.verified != reads.proven, reads.failed
}

// Acknowledge applies the result to the count sampled before the barrier.
func (reads *Reads) Acknowledge(verified uint64, err error) error {
	if reads.failed == nil && err != nil {
		reads.failed = err
	}
	// A concurrent proof that failed meanwhile left the same reads uncertain.
	if reads.failed != nil {
		return reads.failed
	}
	// Only the records checked before this barrier began are covered; one
	// checked meanwhile keeps the transaction unproven.
	// A slower proof that began earlier must not lower what a later one proved.
	reads.proven = max(reads.proven, verified)
	return nil
}
