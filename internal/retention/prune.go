package retention

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"time"
)

// ErrInvalidAge rejects a retention age that is not one positive whole number
// of days, hours or minutes.
var ErrInvalidAge = errors.New("retention age must be a positive whole number of days, hours or minutes, such as 30d, 12h or 90m")

var agePattern = regexp.MustCompile(`^([0-9]{1,12})([dhm])$`)

var ageUnits = map[string]time.Duration{"d": 24 * time.Hour, "h": time.Hour, "m": time.Minute}

// ParseAge parses an --older-than value. Only one unit is accepted so the
// operator's intent is never reinterpreted, and the result is always positive.
func ParseAge(value string) (time.Duration, error) {
	match := agePattern.FindStringSubmatch(value)
	if match == nil {
		return 0, ErrInvalidAge
	}
	count, err := strconv.ParseInt(match[1], 10, 64)
	unit := ageUnits[match[2]]
	if err != nil || count <= 0 || count > math.MaxInt64/int64(unit) {
		return 0, ErrInvalidAge
	}
	return time.Duration(count) * unit, nil
}

// Tally accumulates one invocation's decisions and outcomes. It performs no
// I/O; the caller records each fact once.
type Tally struct {
	Examined       int
	Eligible       int
	Retired        int
	Reclaimed      int
	CleanupPending int
	// Faulted counts examined tasks whose evidence could not be assessed.
	Faulted  int
	Refusals map[Reason]int
	// LogicalCandidates and LogicalRetired are apparent file sizes. They never
	// claim the space a filesystem frees.
	LogicalCandidates int64
	LogicalRetired    int64
}

// NewTally returns an empty tally.
func NewTally() Tally { return Tally{Refusals: map[Reason]int{}} }

// RecordDecision counts one examined task by its decision.
func (t *Tally) RecordDecision(decision Decision) {
	t.Examined++
	if decision.Eligible {
		t.Eligible++
		return
	}
	t.Refusals[decision.Reason]++
}

// RecordFault counts one examined task whose assessment failed.
func (t *Tally) RecordFault() {
	t.Examined++
	t.Faulted++
}

// RecordSizeFault applies to an eligible task already counted by RecordDecision.
func (t *Tally) RecordSizeFault() { t.Faulted++ }

// Refused is the number of examined tasks that were refused.
func (t Tally) Refused() int {
	total := 0
	for _, count := range t.Refusals {
		total += count
	}
	return total
}
