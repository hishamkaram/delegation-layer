package sqlitestore

import (
	"errors"
	"strings"
	"testing"
	"time"

	schedulequota "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/quota"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
)

func TestQuotaHoldDefersForLaterClosedTurnThatCanStillPublish(t *testing.T) {
	for _, laterVerdict := range []string{"committed", "rejected"} {
		t.Run(laterVerdict, func(t *testing.T) { assertQuotaWaitsForLaterPublication(t, laterVerdict) })
	}
}

func assertQuotaWaitsForLaterPublication(t *testing.T, laterVerdict string) {
	t.Helper()
	s, _ := initializedStore(t)
	createSchedule(t, s, testScheduleID)
	ctx := testContext(t)
	policy := schedulequota.DefaultQuotaPolicy()
	policy.Enabled = true
	requireReliabilityWrite(t, s.SetQuotaPolicy(ctx, testScheduleID, policy))
	recordReliabilityOccurrence(t, s, testTaskID, 1000, 1100, "unknown", "")
	recordReliabilityOccurrence(t, s, otherTaskID, 1100, 1200, "closed_without_outcome", "closed_without_outcome")
	requireReliabilityWrite(t, s.RecordResult(ctx, scheduleoccurrence.ResultFact{TaskID: testTaskID, ObservedAt: at(1300), Verdict: "rejected", Code: "provider_quota_exhausted", OutcomeSHA256: strings.Repeat("a", 64), QuotaNotBefore: at(2000)}))
	requireReliabilityWrite(t, s.ConsiderQuotaHold(ctx, testTaskID, at(1301)))
	hold, err := s.QuotaHold(ctx, testScheduleID)
	if err != nil || hold != nil {
		t.Fatalf("inspection readiness became publication coverage: %+v %v", hold, err)
	}
	requireReliabilityWrite(t, s.RecordResult(ctx, scheduleoccurrence.ResultFact{TaskID: otherTaskID, ObservedAt: at(1302), Verdict: laterVerdict, OutcomeSHA256: strings.Repeat("b", 64)}))
	requireReliabilityWrite(t, s.ConsiderQuotaHold(ctx, testTaskID, at(1303)))
	hold, err = s.QuotaHold(ctx, testScheduleID)
	if err != nil {
		t.Fatal(err)
	}
	if (hold == nil) != (laterVerdict == "committed") {
		t.Fatalf("later publication classification lost: verdict=%s hold=%+v", laterVerdict, hold)
	}
}

func TestQuotaHoldRequiresCompleteLaterCoverageAndResumeConsumesSource(t *testing.T) {
	s, _ := initializedStore(t)
	createSchedule(t, s, testScheduleID)
	ctx := testContext(t)
	p := schedulequota.DefaultQuotaPolicy()
	p.Enabled = true
	p.MaxHold = 2 * time.Minute
	requireReliabilityWrite(t, s.SetQuotaPolicy(ctx, testScheduleID, p))
	recordReliabilityOccurrence(t, s, testTaskID, 1000, 1100, "unknown", "")
	recordReliabilityOccurrence(t, s, otherTaskID, 1100, 1200, "unknown", "")
	f := scheduleoccurrence.ResultFact{TaskID: testTaskID, ObservedAt: at(1300), Verdict: "rejected", Code: "provider_quota_exhausted", OutcomeSHA256: strings.Repeat("a", 64), QuotaNotBefore: at(2000)}
	// Project quota advice together with the first validated terminal evidence.
	requireReliabilityWrite(t, s.RecordResult(ctx, f))
	requireReliabilityWrite(t, s.ConsiderQuotaHold(ctx, testTaskID, at(1301)))
	if h, err := s.QuotaHold(ctx, testScheduleID); err != nil || h != nil {
		t.Fatalf("unknown later gap allowed obsolete hold %+v %v", h, err)
	}
	requireReliabilityWrite(t, s.RecordResult(ctx, scheduleoccurrence.ResultFact{TaskID: otherTaskID, ObservedAt: at(1302), Verdict: "not_created", Code: "admission_failed"}))
	requireReliabilityWrite(t, s.ConsiderQuotaHold(ctx, testTaskID, at(1303)))
	h, err := s.QuotaHold(ctx, testScheduleID)
	if err != nil || h == nil || h.Until != at(1423) || !h.Capped {
		t.Fatalf("hold not bounded %+v %v", h, err)
	}
	if _, err := s.ClaimAndArm(ctx, testClaim(testScheduleID, strings.Repeat("c", 32), 1200, 1400)); !errors.Is(err, contract.ErrConflict) {
		t.Fatalf("claim bypassed hold: %v", err)
	}
	requireReliabilityWrite(t, s.ResumeWithHold(ctx, testScheduleID, at(1000)))
	requireReliabilityWrite(t, s.ConsiderQuotaHold(ctx, testTaskID, at(1304)))
	if h, err := s.QuotaHold(ctx, testScheduleID); err != nil || h != nil {
		t.Fatalf("late source recreated cleared hold %+v %v", h, err)
	}
}

func TestQuotaHoldCapDoesNotOverflowSupportedClock(t *testing.T) {
	s, _ := initializedStore(t)
	createSchedule(t, s, testScheduleID)
	ctx := testContext(t)
	p := schedulequota.DefaultQuotaPolicy()
	p.Enabled = true
	requireReliabilityWrite(t, s.SetQuotaPolicy(ctx, testScheduleID, p))
	recordReliabilityOccurrence(t, s, testTaskID, 1000, 1100, "unknown", "")
	latest := time.Unix(0, 9223372036854775807).UTC()
	now := latest.Add(-time.Second)
	requireReliabilityWrite(t, s.RecordResult(ctx, scheduleoccurrence.ResultFact{TaskID: testTaskID, ObservedAt: now, Verdict: "rejected", Code: "provider_quota_exhausted", OutcomeSHA256: strings.Repeat("a", 64), QuotaNotBefore: latest}))
	requireReliabilityWrite(t, s.ConsiderQuotaHold(ctx, testTaskID, now))
	h, err := s.QuotaHold(ctx, testScheduleID)
	if err != nil || h == nil || !h.Until.Equal(latest) || !h.Until.After(now) {
		t.Fatalf("cap overflow changed hold %+v %v", h, err)
	}
}
