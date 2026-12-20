package deadline

import (
	"context"
	"errors"
	"testing"
	"time"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func TestProducerDeadlineValidity(t *testing.T) {
	now := time.Date(2026, time.November, 4, 12, 0, 0, 0, time.UTC)
	for _, offset := range []time.Duration{time.Nanosecond, 85 * time.Second, 24 * time.Hour} {
		if err := ValidateProducer(now.Add(offset), now); err != nil {
			t.Fatalf("valid finite deadline refused: %v", err)
		}
	}
	for _, deadline := range []time.Time{now, now.Add(-time.Nanosecond)} {
		if err := ValidateProducer(deadline, now); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("elapsed deadline accepted: %v", err)
		}
	}
	if err := ValidateProducer(time.Time{}, now); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("zero deadline accepted: %v", err)
	}
	if err := ValidateProducer(time.Date(10000, time.January, 1, 0, 0, 0, 0, time.UTC), now); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("non-canonical deadline accepted: %v", err)
	}
}

func TestProducerDeadlineAcceptsCanonicalMigrationControlBudget(t *testing.T) {
	now := time.Date(2026, time.November, 5, 12, 0, 0, 0, time.UTC)
	// PrivateControlTimeout covers 17 phases. A supported 17-second
	// observation timeout therefore gives the caller a 289-second deadline.
	deadline := now.Add(289 * time.Second)
	if err := ValidateProducer(deadline, now); err != nil {
		t.Fatalf("canonical control deadline rejected by the startup owner: %v", err)
	}
}
