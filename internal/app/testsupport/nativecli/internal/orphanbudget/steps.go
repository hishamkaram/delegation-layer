package orphanbudget

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Steps records how long each named step of the work took, so a run that
// exhausts the budget shows where the time went. It bounds nothing.
type Steps struct {
	current string
	began   time.Time
	spent   []string
}

// Report logs every step. Defer it, so it runs before the fixture's cleanup and
// the last step does not include that time.
func (s *Steps) Report(t *testing.T) {
	t.Helper()
	t.Log(s.report(time.Now(), t.Failed()))
}

// Begin ends the current step and starts the named one.
func (s *Steps) Begin(name string) {
	now := time.Now()
	s.end(now)
	s.current, s.began = name, now
}

func (s *Steps) end(now time.Time) {
	if s.current != "" {
		s.spent = append(s.spent, fmt.Sprintf("%s %s", s.current, now.Sub(s.began).Round(100*time.Millisecond)))
	}
}

func (s *Steps) report(now time.Time, failed bool) string {
	s.end(now)
	summary := "time by step: " + strings.Join(s.spent, ", ")
	if failed && s.current != "" {
		summary += "; failed during " + s.current
	}
	return summary
}
