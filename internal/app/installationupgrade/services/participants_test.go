package services

import (
	"errors"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
)

func TestSchedulerPauseKeepsSpecificHandoffFailure(t *testing.T) {
	const write = "retention_policy_write_unconfirmed"
	fact := &controlfact.ControlFactError{
		ResourceKind: "scheduler", FactKind: "policy", Name: "retention",
		ReasonCode: write, NextAction: "stop_and_report",
	}
	other := *fact
	other.Name = "unrelated"
	cleanup := diagnostic.LockClose.Wrap(errors.New("PRIVATE"))
	err := schedulerPauseFailure(errors.Join(&other, fact, cleanup))
	want := []diagnostic.Code{write, diagnostic.SchedulerPause, diagnostic.LockClose}
	if !slices.Equal(diagnostic.Codes(err), want) || !errors.Is(err, fact) || !errors.Is(err, cleanup) {
		t.Fatalf("lost cause or diagnosis: %v", diagnostic.Codes(err))
	}
	for _, cause := range []error{&other, errors.New(write)} {
		if got := diagnostic.Codes(schedulerPauseFailure(cause)); !slices.Equal(got, []diagnostic.Code{diagnostic.SchedulerPause}) {
			t.Fatalf("unrelated pause failure misclassified: %v", got)
		}
	}
}
