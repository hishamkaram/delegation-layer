package transport

import (
	"errors"
)

// This per-owner set only deduplicates actual command handles. Completion and
// its result remain authoritative in Pending; this owner never calls Wait.
type Settlements struct {
	pending []*Pending
	seen    map[*Pending]struct{}
	err     error
}

func NewSettlements(pending []*Pending) *Settlements {
	results := &Settlements{seen: make(map[*Pending]struct{})}
	results.add(pending)
	return results
}

func (r *Settlements) add(pending []*Pending) {
	for _, handle := range pending {
		if handle == nil {
			continue
		}
		if _, seen := r.seen[handle]; !seen {
			r.seen[handle] = struct{}{}
			r.pending = append(r.pending, handle)
		}
	}
}

func (r *Settlements) record(result CommandResult) {
	r.err = errors.Join(r.err, result.Err)
	r.add(PendingHandles(result.Err))
}

func (r *Settlements) CollectSettled() {
	var waiting []*Pending
	for len(r.pending) > 0 {
		handle := r.pending[0]
		r.pending = r.pending[1:]
		if result, complete := handle.Result(); complete {
			r.record(result)
		} else {
			waiting = append(waiting, handle)
		}
	}
	r.pending = waiting
}

func (r *Settlements) Wait() {
	for len(r.pending) > 0 {
		handle := r.pending[0]
		r.pending = r.pending[1:]
		<-handle.Done()
		if result, complete := handle.Result(); complete {
			r.record(result)
		}
	}
}

// Settled requires every handle to have returned a completed result. A handle
// with no completion channel must never permit lease release.
func (r *Settlements) Settled() bool { return len(r.pending) == 0 }

// NextDone reports the next unresolved handle after CollectSettled. Only its
// completion can advance this ordered walk.
func (r *Settlements) NextDone() <-chan struct{} {
	if len(r.pending) == 0 {
		return nil
	}
	return r.pending[0].Done()
}

func (r *Settlements) Err() error { return r.err }
