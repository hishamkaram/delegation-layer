package queueobservation

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func TestMatchingInspectionObservationRequiresExactSingleSlotGroup(t *testing.T) {
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32)}
	label := identity.Label()
	base := queuestatus.QueueSnapshot{
		Jobs:   []queuestatus.Job{{ID: 7, Label: &label, State: protocol.StateQueued, Group: identity.Group()}},
		Groups: map[string]queuestatus.Group{identity.Group(): {Status: "Running", ParallelTasks: 1}},
	}
	if observation, err := MatchInspection(base, identity, testsupport.ValidBinding()); err != nil || !observation.Matched || observation.Job.ID != 7 {
		t.Fatalf("positive inspection match failed: %+v %v", observation, err)
	}

	target := int64(8)
	cases := map[string]queuestatus.QueueSnapshot{
		"missing group":     {Jobs: base.Jobs, Groups: map[string]queuestatus.Group{}},
		"paused group":      {Jobs: base.Jobs, Groups: map[string]queuestatus.Group{identity.Group(): {Status: "Paused", ParallelTasks: 1}}},
		"parallel group":    {Jobs: base.Jobs, Groups: map[string]queuestatus.Group{identity.Group(): {Status: "Running", ParallelTasks: 2}}},
		"wrong job group":   {Jobs: []queuestatus.Job{{ID: 7, Label: &label, State: protocol.StateQueued, Group: "default"}}, Groups: base.Groups},
		"unknown job state": {Jobs: []queuestatus.Job{{ID: 7, Label: &label, State: protocol.StateUnknown, Group: identity.Group()}}, Groups: base.Groups},
		"duplicate label":   {Jobs: append(slices.Clone(base.Jobs), queuestatus.Job{ID: 8, Label: &label, State: protocol.StateQueued, Group: identity.Group()}), Groups: base.Groups},
		"wrong target":      {Jobs: base.Jobs, Groups: base.Groups},
	}
	for name, snapshot := range cases {
		t.Run(name, func(t *testing.T) {
			candidate := identity
			if name == "wrong target" {
				candidate.NumericTaskID = &target
			}
			observation, err := MatchInspection(snapshot, candidate, testsupport.ValidBinding())
			if !errors.Is(err, protocol.ErrUnknown) || observation.Matched {
				t.Fatalf("unsafe inspection observation accepted: %+v %v", observation, err)
			}
		})
	}
}

func TestInspectionIdentityValidationRejectsInvalidIDsAndNegativeTarget(t *testing.T) {
	cases := []protocol.InspectionIdentity{
		{RootID: "bad", TaskID: strings.Repeat("b", 32)},
		{RootID: strings.Repeat("a", 32), TaskID: "bad"},
	}
	negative := int64(-1)
	cases = append(cases, protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32), NumericTaskID: &negative})
	for _, identity := range cases {
		if err := ValidateInspection(identity); err == nil {
			t.Fatalf("invalid inspection identity accepted: %+v", identity)
		}
	}
}
