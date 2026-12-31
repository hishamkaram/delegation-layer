package attach

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
)

// lastLines bounds how many waiting lines are answered before the end.
const lastLines = 64

// listen is the pause of the watch. A line of input ends it early and is
// answered here, so one loop owns the cursor, the input and the output. heard
// reports whether anything came.
func (s *session) listen(ctx context.Context, pause time.Duration) (heard bool, err error) {
	if s.input == nil || s.input.Ended() {
		return false, wait(ctx, pause)
	}
	line, heard, err := s.input.Next(ctx, pause)
	if err != nil || line == nil {
		return heard, err
	}
	return true, s.answer(ctx, *line)
}

// answerWaiting answers the lines that came before the watch saw the end. None
// of them can change it: the task takes no new message any more.
func (s *session) answerWaiting(ctx context.Context) error {
	if s.input == nil {
		return nil
	}
	for range lastLines {
		line, _, err := s.input.Next(ctx, 0)
		if err != nil || line == nil {
			return err
		}
		if err = s.answer(ctx, *line); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) answer(ctx context.Context, line input.Line) error {
	submission := s.submit(ctx, line)
	return s.send(record.Record{Type: record.TypeSubmission, Submission: &submission})
}
