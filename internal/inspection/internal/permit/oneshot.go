// Package permit shares single-use state between inspection journals.
// Only each journal can issue its action-specific permits.
package permit

import (
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// OneShot is shared by all copies of a claimed permit. Its zero value
// is unused. The nil pointer in a permit that was never issued is invalid.
type OneShot struct {
	mu       sync.Mutex
	consumed bool
}

// Use succeeds exactly once, before the external action.
func (s *OneShot) Use() error {
	if s == nil {
		return task.ErrInvalidPermit
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.consumed {
		return task.ErrPermitAlreadyUsed
	}
	s.consumed = true
	return nil
}
