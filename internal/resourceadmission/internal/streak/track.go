package streak

import (
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	guardlimits "github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/limits"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

// track accumulates one metric's sequence of outcomes.
type track struct {
	seen        bool
	streak      int
	critical    bool
	sustained   bool
	baselineHot bool
	unknown     resourceadmission.Reason
}

// baseline folds the first sample of an instantaneous metric. Only a critical
// sample counts at once; a hot baseline is not part of the required streak
// but still needs a following interval to be confirmed or cleared.
func (t *track) baseline(o verdict.Outcome) {
	if o.State == verdict.StateHot {
		t.seen = true
		t.baselineHot = true
		return
	}
	t.record(o)
}

// pending reports that the metric is hot but not yet confirmed, so sampling
// must continue.
func (t *track) pending() bool {
	return !t.confirmed() && (t.streak > 0 || t.baselineHot)
}

// record folds one outcome into the sequence. A clear outcome ends the streak.
// An unknown outcome ends the streak and marks only this metric unavailable.
func (t *track) record(o verdict.Outcome) {
	if o.State == verdict.StateSkipped {
		return
	}
	t.seen = true
	t.baselineHot = false
	switch o.State {
	case verdict.StateCritical:
		t.critical = true
	case verdict.StateHot:
		t.streak++
		if t.streak >= guardlimits.RequiredStreak {
			t.sustained = true
		}
	case verdict.StateUnknown:
		t.streak = 0
		t.unknown = o.Reason
	case verdict.StateClear, verdict.StateSkipped:
		t.streak = 0
		if o.Reason != "" {
			t.unknown = o.Reason
		}
	}
}

func (t *track) confirmed() bool { return t.critical || t.sustained }

// invalidate drops any verdict, including a confirmed pressure, and marks the
// metric unavailable.
func (t *track) invalidate(reason resourceadmission.Reason) {
	if !t.seen {
		return
	}
	*t = track{seen: true, unknown: reason}
}

// expire marks an unfinished metric unavailable when the monitoring deadline
// stops sampling. A confirmed pressure stands.
func (t *track) expire(reason resourceadmission.Reason) {
	if t.seen && !t.confirmed() {
		t.unknown = reason
	}
}
