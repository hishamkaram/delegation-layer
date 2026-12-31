package accounting

import (
	"math"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// Turn derives from app-server usage updates the totals codex exec reports for
// the same turn. Each update carries running totals for the conversation. Like
// exec, it adds every increase since the previous update, starting from zero,
// so a total that Codex restarts at a lower value loses nothing.
type Turn struct {
	total    *Totals
	previous Totals
}

// Observe adds the update for this turn. tokenUsage is the native object that
// holds the running totals.
func (t *Turn) Observe(tokenUsage providerjson.Value) {
	fields, err := tokenUsage.Object("total")
	if err != nil {
		t.MarkUnreadable()
		return
	}
	running, ok := fields["total"]
	if !ok {
		t.MarkUnreadable()
		return
	}
	reported, reliable := parseCurrentUsage(running, appServerCounters)
	if !reliable {
		t.MarkUnreadable()
	}
	total := t.present()
	reliable = add(&total.input, &t.previous.input, reported.input)
	reliable = add(&total.cachedInput, &t.previous.cachedInput, reported.cachedInput) && reliable
	reliable = add(&total.cacheWrite, &t.previous.cacheWrite, reported.cacheWrite) && reliable
	reliable = add(&total.output, &t.previous.output, reported.output) && reliable
	reliable = add(&total.reasoning, &t.previous.reasoning, reported.reasoning) && reliable
	if !reliable {
		t.MarkUnreadable()
	}
}

// MarkUnreadable records an update that could not be interpreted, so the
// remaining counters may be incomplete.
func (t *Turn) MarkUnreadable() { t.present().unreliable = true }

// Totals returns nil when Codex reported no usage for the turn.
func (t *Turn) Totals() *Totals { return t.total }

func (t *Turn) present() *Totals {
	if t.total == nil {
		t.total = &Totals{present: true}
	}
	return t.total
}

// add reports false when the sum does not fit and leaves the counter as it was.
func add(total, previous **int64, reported *int64) bool {
	if reported == nil {
		return true
	}
	sum, last := int64(0), int64(0)
	if *total != nil {
		sum = **total
	}
	if *previous != nil {
		last = **previous
	}
	increase := max(0, *reported-last)
	*previous = reported
	if increase > math.MaxInt64-sum {
		return false
	}
	sum += increase
	*total = &sum
	return true
}
