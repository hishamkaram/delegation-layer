package attach

import (
	"context"
	"slices"
	"time"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// heldLimit is how long stdout waits for one message that is being saved.
const heldLimit = time.Second

// horizon is how much stdout may be sent before the journal is read again. A
// message is saved with the size that stdout had then, so a message that is not
// in the journal yet belongs after everything within the horizon.
type horizon struct {
	size int64
	// err is why stdout could not be looked at. It is reported after the state.
	err error
}

// look measures stdout. Whoever measured it earlier for a message must have
// saved that message before the journal is read, so while one is being saved
// the horizon stays where it was. A writer that takes too long holds back only
// the order, not the output.
func (s *session) look(ctx context.Context) horizon {
	size, err := s.observeStdout(ctx)
	// While something is held, the look goes on until nobody saves any more. A
	// later message then does not get what is left of this one's time.
	if err != nil || !s.request.RequestedConfig.Interactive || size <= s.shown && s.held.IsZero() {
		return horizon{size: size, err: err}
	}
	complete, err := s.journal.follower.Complete(ctx)
	switch {
	case err != nil:
		return horizon{err: err}
	case complete:
		s.held = time.Time{}
	case s.held.IsZero():
		s.held = time.Now()
		return horizon{size: s.shown}
	case time.Since(s.held) < heldLimit:
		return horizon{size: s.shown}
	}
	return horizon{size: size}
}

// renew is asked after the journal was read. If a message that was waited for
// has arrived, whoever saves now saves another one, and that one is waited for
// as long. The message brings all the output before it, so none waits for ever.
// A message without a place brings none and changes nothing.
func (s *session) renew(until horizon) horizon {
	placed := func(event taskinteraction.InteractionEvent) bool { return event.StdoutBytes != nil }
	if until.err != nil || s.held.IsZero() || !slices.ContainsFunc(s.journal.unsent, placed) {
		return until
	}
	s.held = time.Now()
	return horizon{size: s.shown}
}

// observeStdout returns a size that both forms of stdout can be read to. The
// file may grow between the two looks.
func (s *session) observeStdout(ctx context.Context) (int64, error) {
	smallest, found := int64(0), false
	for _, followed := range s.streams {
		if followed.name != stdout {
			continue
		}
		size, err := followed.observe(ctx, s.store, s.request.TaskID)
		if err != nil {
			return 0, err
		}
		if !found || size < smallest {
			smallest, found = size, true
		}
	}
	return smallest, nil
}
