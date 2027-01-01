package observation

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Answer is one destination answer with the facts that order it.
type Answer struct {
	Response protocol.Response
	// Preceding is the Newest sequence read before the request was sent. Zero
	// without that reading: the answer then follows no kept observation.
	Preceding uint64
	// ReceivedAt is when the answer arrived.
	ReceivedAt time.Time
}

// Placement is what the cache did with an answer.
type Placement int

const (
	// Kept made the answer the newest observation.
	Kept Placement = iota
	// Settled left the newest observation in place. It names the task's final
	// result, which the answer cannot change.
	Settled
	// Unordered left the newest observation in place. It was kept while the
	// answer's request was out, and either may describe the older state. Only
	// an answer to a new request can say which state is current.
	Unordered
)

// place orders an answer after the newest kept observation, which is zero
// without one. A final publication never changes, so it goes before any answer
// that does not name one: that answer is older, or, like a steer answer, does
// not say how the task ended. A task can wait for the person and work again,
// so no other state orders two answers, and only the requests do: an answer
// follows what was kept before its request. Journal order decides that, because
// the wall clock can step between the two.
func place(answer Answer, kept Record) Placement {
	ends, ended := final(answer.Response), final(kept.Response)
	switch {
	case ended && !ends:
		return Settled
	case ends && !ended, answer.follows(kept):
		return Kept
	case ended:
		return Settled
	}
	return Unordered
}

// follows reports whether kept was there before the answer's request was sent.
func (a Answer) follows(kept Record) bool { return kept.Sequence <= a.Preceding }

// next returns the record that a kept answer becomes after the newest one.
func next(answer Answer, kept Record) (Record, Placement, error) {
	placement, at := Kept, answer.ReceivedAt
	if kept.Sequence > 0 {
		if placement = place(answer, kept); placement != Kept {
			return Record{}, placement, nil
		}
		keptAt, err := time.Parse(time.RFC3339Nano, kept.ObservedAt)
		if err != nil {
			return Record{}, placement, fmt.Errorf("%w: invalid observation timestamp", protocol.ErrProtocol)
		}
		at = observedAt(answer, kept, keptAt)
	}
	if kept.Sequence == ^uint64(0) {
		return Record{}, placement, fmt.Errorf("%w: observation sequence exhausted", protocol.ErrProtocol)
	}
	return Record{Sequence: kept.Sequence + 1, ObservedAt: at.UTC().Format(time.RFC3339Nano), Response: answer.Response}, placement, nil
}

// observedAt dates a kept answer. A final one can be kept although it does not
// follow the newest observation, and may have arrived before it. The result
// still held when that one arrived, so it takes that later time and readers
// never see time go back.
func observedAt(answer Answer, kept Record, keptAt time.Time) time.Time {
	if !answer.follows(kept) && keptAt.After(answer.ReceivedAt) {
		return keptAt
	}
	return answer.ReceivedAt
}

// final reports whether a response names the task's committed or rejected
// outcome. An envelope this build cannot read names none.
func final(response protocol.Response) bool {
	var report struct {
		Publication string `json:"publication"`
	}
	if err := json.Unmarshal(response.Envelope, &report); err != nil {
		return false
	}
	publication, known := task.ParsePublication(report.Publication)
	return known && publication.Terminal()
}
