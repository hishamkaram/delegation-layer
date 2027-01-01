package attach

import "context"

// horizon is how much stdout may be sent before the journal is read again. A
// message is saved with the size that stdout had then, so a message that is not
// in the journal yet belongs after everything within the horizon.
type horizon struct {
	size int64
	// held means that there is more stdout, but a message is being saved.
	held bool
	// err is why stdout could not be looked at. It is reported after the state.
	err error
}

// look measures stdout. Whoever measured it earlier for a message must have
// saved that message before the journal is read, so while one is being saved
// the horizon stays where it was. That has no time limit: the kernel frees the
// journal of a writer that died, and a task cannot go on for long without it.
func (s *session) look(ctx context.Context) horizon {
	size, err := s.observeStdout(ctx)
	if err != nil || size <= s.shown || !s.placed() {
		return horizon{size: size, err: err}
	}
	complete, err := s.journal.follower.Complete(ctx)
	if err != nil {
		return horizon{err: err}
	}
	if !complete {
		return horizon{size: s.shown, held: true}
	}
	return horizon{size: size}
}

// placed reports that messages can say where they belong in stdout. Those of an
// earlier release do not, and must not hold it back for nothing.
func (s *session) placed() bool {
	return s.request.RequestedConfig.Interactive && (s.journal.observed == nil || s.journal.observed.Capabilities.AcceptsVersion4())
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
