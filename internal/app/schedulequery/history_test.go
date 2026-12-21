package schedulequery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsehuman"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

type historyResult struct {
	response controlresponse.Envelope
	code     int
	err      error
}

func capturePage(response controlresponse.Envelope, code int, err error) historyResult {
	return historyResult{response: response, code: code, err: err}
}

func TestScheduleHistoryMixedExclusivePagination(t *testing.T) {
	_, store, definition := schedulefixture.New(t)
	first, end, last := schedulefixture.SeedHistory(t, store, definition)
	args := commandinput.Values{ScheduleAction: "history", ScheduleID: definition.ScheduleID, ScheduleLimit: 2}
	result := capturePage(scheduleHistory(t.Context(), store, args, controlresponse.New("schedule")))
	page := requireScheduleHistoryPage(t, result)
	if len(page.Entries) != 2 || page.Entries[0].Occurrence == nil {
		t.Fatalf("mixed page omitted its occurrence: %+v", page)
	}
	if page.Entries[0].Kind != "occurrence" || page.Entries[0].Occurrence.TaskID != last.TaskID || page.Entries[1].Kind != "skip" || page.NextBefore != end.Format(time.RFC3339Nano) {
		t.Fatalf("mixed page: %+v", page)
	}
	span := page.Entries[1].Skip
	if span == nil || !span.From.Equal(first.Due) || !span.To.Equal(end) || span.Reason != contract.SkipMissedUnavailable {
		t.Fatalf("compact interval changed: %+v", span)
	}
	args.ScheduleBefore = page.NextBefore
	older := requireScheduleHistoryPage(t, capturePage(scheduleHistory(t.Context(), store, args, controlresponse.New("schedule"))))
	if len(older.Entries) != 1 || older.NextBefore != "" {
		t.Fatalf("older page: %+v", older)
	}
	schedulefixture.AssertReleased(t, older.Entries[0].Occurrence, first)
	assertScheduleHistoryWire(t, result.response)
}

func requireScheduleHistoryPage(t *testing.T, result historyResult) *scheduleview.HistoryResponse {
	t.Helper()
	if result.err != nil || result.code != 0 || result.response.ScheduleHistory == nil {
		t.Fatalf("history query failed: %+v", result)
	}
	return result.response.ScheduleHistory
}

func assertScheduleHistoryWire(t *testing.T, response controlresponse.Envelope) {
	t.Helper()
	var output bytes.Buffer
	if err := responsejson.Write(&output, response); err != nil {
		t.Fatal(err)
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	row := decoded.ScheduleHistory.Entries[0].Occurrence
	if row.Observation.Provenance != "unobserved" || row.Observation.ObservedAt != nil || row.Observation.Liveness != "undetermined" || row.Observation.Publication != "unknown" || row.Reservation != "active" || row.Release != nil {
		t.Fatalf("unobserved occurrence misrepresented: %+v", row)
	}
	output.Reset()
	if err := responsehuman.Write(&output, response); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "provenance=unobserved") || !strings.Contains(output.String(), "from_exclusive=") || !strings.Contains(output.String(), "schedule execution "+row.TaskID) {
		t.Fatalf("human history missing semantics: %q", output.String())
	}
}

func TestScheduleHistoryNewerInsertDoesNotRepeatOlderPage(t *testing.T) {
	_, store, definition := schedulefixture.New(t)
	first, end, last := schedulefixture.SeedHistory(t, store, definition)
	args := commandinput.Values{ScheduleAction: "history", ScheduleID: definition.ScheduleID, ScheduleLimit: 2}
	initial := capturePage(scheduleHistory(t.Context(), store, args, controlresponse.New("schedule")))
	if initial.err != nil {
		t.Fatal(initial.err)
	}
	newEnd := last.Due.Add(10 * time.Minute)
	if err := store.RecordSkip(t.Context(), contract.Skip{ScheduleID: definition.ScheduleID, ExpectedCursor: last.Due, Span: contract.SkipSpan{From: last.Due, To: newEnd, Reason: contract.SkipOverlapActive}}); err != nil {
		t.Fatal(err)
	}
	args.ScheduleBefore = initial.response.ScheduleHistory.NextBefore
	older := capturePage(scheduleHistory(t.Context(), store, args, controlresponse.New("schedule")))
	if older.err != nil || len(older.response.ScheduleHistory.Entries) != 1 || older.response.ScheduleHistory.Entries[0].Occurrence.TaskID != first.TaskID {
		t.Fatalf("older page changed after insert: %+v", older)
	}
	args.ScheduleBefore = ""
	newest := capturePage(scheduleHistory(t.Context(), store, args, controlresponse.New("schedule")))
	if newest.err != nil || newest.response.ScheduleHistory.Entries[0].Skip == nil || !newest.response.ScheduleHistory.Entries[0].Endpoint.Equal(newEnd) || newest.response.ScheduleHistory.NextBefore == end.Format(time.RFC3339Nano) {
		t.Fatalf("new first page does not include newer insert: %+v", newest)
	}
}

func TestScheduleHistoryEmptyMissingAndRetainedStates(t *testing.T) {
	_, store, definition := schedulefixture.New(t)
	args := commandinput.Values{ScheduleAction: "history", ScheduleID: definition.ScheduleID, ScheduleLimit: 50}
	empty := capturePage(scheduleHistory(t.Context(), store, args, controlresponse.New("schedule")))
	if empty.err != nil || empty.response.ScheduleHistory == nil || empty.response.ScheduleHistory.Entries == nil || len(empty.response.ScheduleHistory.Entries) != 0 {
		t.Fatalf("existing empty schedule: %+v", empty)
	}
	schedulefixture.SeedHistory(t, store, definition)
	current := contract.StateEnabled
	for _, state := range []contract.State{contract.StatePaused, contract.StateDeleted} {
		if err := store.ChangeState(t.Context(), contract.StateChange{ScheduleID: definition.ScheduleID, From: current, To: state}); err != nil {
			t.Fatal(err)
		}
		result := capturePage(scheduleHistory(t.Context(), store, args, controlresponse.New("schedule")))
		if result.err != nil || result.code != 0 || len(result.response.ScheduleHistory.Entries) != 3 {
			t.Fatalf("state=%s history=%+v", state, result)
		}
		current = state
	}
	args.ScheduleID = strings.Repeat("f", 32)
	missing := capturePage(scheduleHistory(t.Context(), store, args, controlresponse.New("schedule")))
	if missing.code != 1 || !errors.Is(missing.err, fs.ErrNotExist) {
		t.Fatalf("missing schedule: %+v", missing)
	}
}

func TestScheduleHistoryResponseRejectsOversizeAuthority(t *testing.T) {
	response := controlresponse.New("schedule")
	response.ScheduleHistory = &scheduleview.HistoryResponse{ScheduleID: schedulefixture.ID, NextBefore: strings.Repeat("x", commandoutput.MaxJSONResponseBytes)}
	var output bytes.Buffer
	if err := responsejson.Write(&output, response); !errors.Is(err, commandoutput.ErrJSONResponseTooLarge) || output.Len() != 0 {
		t.Fatalf("authoritative cursor truncated or emitted: bytes=%d err=%v", output.Len(), err)
	}
	if len(response.ScheduleHistory.NextBefore) != commandoutput.MaxJSONResponseBytes {
		t.Fatal("failed presentation mutated the authoritative cursor")
	}
}

type scheduleHistoryFaultStore struct {
	contract.Store
	err error
}

func (s scheduleHistoryFaultStore) History(context.Context, contract.HistoryPage) (contract.HistoryPageResult, error) {
	return contract.HistoryPageResult{}, s.err
}

func TestScheduleHistoryFailureRetainsJoinedCause(t *testing.T) {
	_, store, _ := schedulefixture.New(t)
	privateFault := errors.New("private lower-level diagnostic")
	args := commandinput.Values{ScheduleAction: "history", ScheduleID: schedulefixture.ID, ScheduleLimit: 50}
	for _, testCase := range []struct {
		err  error
		code string
	}{
		{err: task.ErrLockBusy, code: "database_busy"},
		{err: errors.Join(fs.ErrNotExist, task.ErrInvariantFault, privateFault), code: "invalid_evidence"},
	} {
		result := capturePage(scheduleHistory(t.Context(), scheduleHistoryFaultStore{Store: store, err: testCase.err}, args, controlresponse.New("schedule")))
		if result.code != 1 || !errors.Is(result.err, testCase.err) || result.response.ScheduleQueryError == nil || result.response.ScheduleQueryError.Code != testCase.code || result.response.ScheduleHistory.Entries != nil {
			t.Fatalf("query failure hidden or became empty success: %+v", result)
		}
		var output bytes.Buffer
		if err := responsejson.WriteResponse(&output, "schedule", &result.response, result.err); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(output.String(), privateFault.Error()) {
			t.Fatal("query exposed internal failure diagnostics")
		}
	}
}

func TestScheduleHistoryIncludesCachedResult(t *testing.T) {
	_, store, definition := schedulefixture.New(t)
	first, _, _ := schedulefixture.SeedHistory(t, store, definition)
	writer, ok := store.(contract.ReliabilityStore)
	if !ok {
		t.Fatal("store lacks result owner")
	}
	fact := scheduleoccurrence.ResultFact{TaskID: first.TaskID, ObservedAt: first.Due.Add(3 * time.Second), Verdict: "rejected", Code: "provider_authentication_failed", OutcomeSHA256: strings.Repeat("d", 64)}
	if err := writer.RecordResult(t.Context(), fact); err != nil {
		t.Fatal(err)
	}
	page := requireScheduleHistoryPage(t, capturePage(scheduleHistory(t.Context(), store, commandinput.Values{ScheduleAction: "history", ScheduleID: definition.ScheduleID, ScheduleLimit: 10}, controlresponse.New("schedule"))))
	data, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Entries []struct {
			Occurrence *struct {
				TaskID   string     `json:"task_id"`
				Code     string     `json:"result_code"`
				Status   string     `json:"result_status"`
				Observed *time.Time `json:"result_observed_at"`
			} `json:"occurrence"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	for _, entry := range wire.Entries {
		if entry.Occurrence != nil && entry.Occurrence.TaskID == first.TaskID {
			got := entry.Occurrence
			if got.Code != fact.Code || got.Status != fact.Verdict || got.Observed == nil || !got.Observed.Equal(fact.ObservedAt) {
				t.Fatalf("cached result missing: %+v", got)
			}
			return
		}
	}
	t.Fatal("cached occurrence missing")
}
