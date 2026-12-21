package inspectioncompletion

import (
	"errors"
	"testing"
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
)

func TestValidateTimelyCompletedInspectionEvidenceUsesIndependentDeadlines(t *testing.T) {
	deadline := time.Unix(200, 0).UTC()
	completion := inspectioncontract.CompletionRecord{CompletedAt: deadline.Add(-2 * time.Second).Format(time.RFC3339Nano)}
	result := inspectioncontract.ResultRecord{Reason: inspectioncontract.ResultEligible}
	for _, tc := range []struct {
		name        string
		termination lifetimerecord.LifetimeTerminationRecord
		want        error
	}{
		{
			name: "late",
			termination: lifetimerecord.LifetimeTerminationRecord{
				Cause: lifetimerecord.LifetimeTerminationCompleted, ScopeEmpty: true,
				ObservedAt: deadline.Format(time.RFC3339Nano),
			},
			want: inspectioncontract.ErrAdmissionExpired,
		},
		{
			name: "scope empties before completion publication",
			termination: lifetimerecord.LifetimeTerminationRecord{
				Cause: lifetimerecord.LifetimeTerminationCompleted, ScopeEmpty: true,
				ObservedAt: deadline.Add(-3 * time.Second).Format(time.RFC3339Nano),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(deadline, result, completion, &tc.termination, true)
			if !errors.Is(err, tc.want) {
				t.Fatalf("timing validation error=%v want=%v", err, tc.want)
			}
		})
	}
}
