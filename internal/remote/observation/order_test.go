package observation

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
)

func TestPlaceOrdersAnswers(t *testing.T) {
	const working, committed, rejected = `{"publication":"pending"}`, `{"publication":"committed"}`, `{"publication":"rejected"}`
	for _, test := range []struct {
		name, kept, answer string
		follows            bool
		want               Placement
	}{
		{"later state", working, working, true, Kept},
		{"overlapping state", working, working, false, Unordered},
		{"later result", working, committed, true, Kept},
		{"overlapping result", working, rejected, false, Kept},
		{"later answer without the result", committed, working, true, Settled},
		{"overlapping answer without the result", rejected, working, false, Settled},
		{"later answer with the result", committed, committed, true, Kept},
		{"overlapping answer with the result", committed, committed, false, Settled},
		{"later answer without an envelope", committed, "", true, Settled},
		{"later answer with an unreadable publication", committed, `{"publication":2}`, true, Settled},
		{"later answer with an unknown publication", committed, `{"publication":"revised"}`, true, Settled},
	} {
		t.Run(test.name, func(t *testing.T) {
			kept := Record{Sequence: 7, Response: protocol.Response{Envelope: []byte(test.kept)}}
			answer := Answer{Response: protocol.Response{Envelope: []byte(test.answer)}, Preceding: 7}
			if !test.follows {
				answer.Preceding = 6
			}
			if got := place(answer, kept); got != test.want {
				t.Fatalf("placement = %d, want %d", got, test.want)
			}
		})
	}
}

func TestObservedAtDatesTheAnswerNotItsSave(t *testing.T) {
	arrived := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	later := arrived.Add(time.Minute)
	kept := Record{Sequence: 7}
	for _, test := range []struct {
		name      string
		preceding uint64
		keptAt    time.Time
		want      time.Time
	}{
		{"after the kept answer", 7, arrived.Add(-time.Minute), arrived},
		{"after a clock rollback", 7, later, arrived},
		{"overlapping an earlier arrival", 6, arrived.Add(-time.Minute), arrived},
		{"overlapping a later arrival", 6, later, later},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := observedAt(Answer{Preceding: test.preceding, ReceivedAt: arrived}, kept, test.keptAt); !got.Equal(test.want) {
				t.Fatalf("observed at %s, want %s", got, test.want)
			}
		})
	}
}
