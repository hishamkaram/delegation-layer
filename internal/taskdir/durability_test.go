package taskdir

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
)

// Only a store proof constructs a usable Durable. The zero value, and a
// value that was never proven, are refused at Require with an invalid permit
// and release nothing of what they hold.
func TestUnprovenDurableIsRefusedAndReleasesNothing(t *testing.T) {
	if value, err := (Durable[lifetimeclosure.LifetimeEvidence]{}).Require(); !errors.Is(err, task.ErrInvalidPermit) || value.Intent != nil || value.Termination != nil {
		t.Fatalf("zero Durable = %+v, %v; want an invalid permit and no evidence", value, err)
	}
	if value, err := (Durable[string]{value: "visible, never proven"}).Require(); !errors.Is(err, task.ErrInvalidPermit) || value != "" {
		t.Fatalf("unproven Durable = %q, %v; want an invalid permit and no value", value, err)
	}
	if value, err := durable("proven").Require(); err != nil || value != "proven" {
		t.Fatalf("proven Durable = %q, %v; want its value", value, err)
	}
}
