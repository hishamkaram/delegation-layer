package scheduleresult_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/readiness"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleresult"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	schedulehookcontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/hook"
	"github.com/hishamkaram/delegation-layer/internal/task"
	authdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/authentication"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

func TestSchedulerAuthenticationResultFlowsToCachedConsumers(t *testing.T) {
	_, store, definition := schedulefixture.New(t)
	definition.ScheduleID = strings.Repeat("f", 32)
	definition.Hook = &schedulehookcontract.FailureHook{Executable: filepath.Join(t.TempDir(), "hook"), Threshold: 1, Timeout: time.Second}
	if err := store.CreateSchedule(t.Context(), definition); err != nil {
		t.Fatal(err)
	}
	first, _, last := schedulefixture.SeedHistory(t, store, definition)
	writer, ok := store.(contract.ReliabilityStore)
	if !ok {
		t.Fatal("store lacks result owner")
	}
	input := int64(7)
	outcome := &taskoutcome.OutcomeRecord{Verdict: task.VerdictRejected, Diagnostics: []outputdiagnostic.OutputDiagnostic{{Code: "optional_usage_unavailable", Message: "optional usage malformed"}, authdiagnostic.ProviderAuthenticationFailureDiagnostic()}, Usage: []taskusage.UsageMetadata{{Scope: taskusage.UsageScopeMainAgent, Source: taskusage.UsageSourceProviderEnvelope, Reliability: taskusage.UsageReliabilityUnreliable, InputTokens: &input}}}
	fact := scheduleresult.Grade(first, taskfacts.TaskEvidence{Exists: true, OutcomeSHA256: strings.Repeat("a", 64), Inspection: &taskfacts.TaskInspection{Outcome: outcome}}, readiness.PassiveTaskObservation{Publication: task.PublicationRejected}, time.Now().UTC())
	if fact.Code != "provider_authentication_failed" || fact.Verdict != "rejected" {
		t.Fatalf("result misattributed: %+v", fact)
	}
	if err := writer.RecordResult(t.Context(), fact); err != nil {
		t.Fatal(err)
	}
	later := fact
	later.TaskID = last.TaskID
	later.ObservedAt = fact.ObservedAt.Add(time.Second)
	if err := writer.RecordResult(t.Context(), later); err != nil {
		t.Fatal(err)
	}
	requireCachedAuthenticationHistory(t, store, definition.ScheduleID, first.TaskID, fact.Code)
	health, err := writer.Health(t.Context(), definition.ScheduleID, fact.ObservedAt)
	if err != nil || health.DominantFailureCode != fact.Code {
		t.Fatalf("health=%+v err=%v", health, err)
	}
	notification, err := writer.ClaimNotification(t.Context(), definition.ScheduleID, strings.Repeat("9", 32), fact.ObservedAt)
	if err != nil || notification == nil || notification.FailureCode != fact.Code {
		t.Fatalf("hook notification=%+v err=%v", notification, err)
	}
}

func requireCachedAuthenticationHistory(t *testing.T, store contract.Store, scheduleID, taskID, code string) {
	t.Helper()
	page, err := store.History(t.Context(), contract.HistoryPage{ScheduleID: scheduleID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range page.Entries {
		occurrence, ok := entry.Occurrence()
		if ok && occurrence.TaskID == taskID {
			response := scheduleview.ProjectOccurrence(occurrence)
			found = true
			if response.ResultCode != code || response.ResultStatus != "rejected" || response.ResultObservedAt == nil {
				t.Fatalf("history lost attribution: %+v", response)
			}
		}
	}
	if !found {
		t.Fatal("history lost result")
	}
}
