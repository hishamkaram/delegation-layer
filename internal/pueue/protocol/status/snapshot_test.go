// Package status decodes Pueue queue observations and their scheduling facts.
package status

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

const (
	FixtureVersion = "4.0.4"
	statusTestTime = "2026-09-13T20:00:00.123456789Z"
)

func TestParseActualQueuedStatusFixture(t *testing.T) {
	data, err := os.ReadFile("../../testdata/status-4.0.4-queued.json")
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := ParseStatus(data, FixtureVersion)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].ID != 0 || jobs[0].State != protocol.StateQueued || jobs[0].Label == nil || *jobs[0].Label != "fixture:queued" || jobs[0].originalCommand != "finite-fixture literal-argument" {
		t.Fatalf("actual serialized response was misread: %+v", jobs)
	}
}

func statusTestPayload(t *testing.T, jobs map[string]any, groups map[string]any) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{"tasks": jobs, "groups": groups})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func statusTestJob(id int64, label any, state map[string]any) map[string]any {
	return map[string]any{
		"id":               id,
		"created_at":       statusTestTime,
		"original_command": "runner --root /tmp/task",
		"command":          "runner --root /tmp/task",
		"path":             "/tmp",
		"envs":             map[string]string{},
		"group":            "default",
		"dependencies":     []int64{},
		"priority":         int32(0),
		"label":            label,
		"status":           state,
	}
}

func TestParseStatusAcceptsEverySupportedLifecycleState(t *testing.T) {
	states := map[string]map[string]any{
		"Queued":  {"Queued": map[string]any{"enqueued_at": statusTestTime}},
		"Running": {"Running": map[string]any{"enqueued_at": statusTestTime, "start": statusTestTime}},
		"Paused":  {"Paused": map[string]any{"enqueued_at": statusTestTime, "start": statusTestTime}},
		"Stashed": {"Stashed": map[string]any{"enqueue_at": nil}},
		"Done":    {"Done": map[string]any{"enqueued_at": statusTestTime, "start": statusTestTime, "end": statusTestTime, "result": "Success"}},
		"Locked":  {"Locked": map[string]any{"previous_status": map[string]any{"Queued": map[string]any{"enqueued_at": statusTestTime}}}},
	}
	expected := map[string]protocol.State{"Queued": protocol.StateQueued, "Running": protocol.StateRunning, "Paused": protocol.StateRunning, "Stashed": protocol.StateStashed, "Done": protocol.StateEnded, "Locked": protocol.StateUnknown}
	for name, state := range states {
		t.Run(name, func(t *testing.T) {
			jobs := map[string]any{"7": statusTestJob(7, "delegate:"+strings.Repeat("a", 32)+":"+strings.Repeat("b", 32), state)}
			jobsData := statusTestPayload(t, jobs, map[string]any{})
			parsed, err := ParseStatus(jobsData, FixtureVersion)
			if err != nil {
				t.Fatal(err)
			}
			if len(parsed) != 1 || parsed[0].ID != 7 || parsed[0].State != expected[name] {
				t.Fatalf("unexpected rows: %+v", parsed)
			}
		})
	}
}

func TestParseStatusPreservesStashedWithFutureFields(t *testing.T) {
	job := statusTestJob(7, "label", map[string]any{
		"Stashed": map[string]any{"enqueue_at": nil, "future_state_field": "ignored"},
	})
	data := statusTestPayload(t, map[string]any{"7": job}, map[string]any{
		"default": map[string]any{"status": "Running", "parallel_tasks": 0, "future_group_field": true},
	})
	parsed, err := ParseStatus(data, "pueue future")
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 1 || parsed[0].State != protocol.StateStashed {
		t.Fatalf("stashed row was not retained: %+v", parsed)
	}
}

func TestParseStatusTreatsScheduledStashedAsUnknown(t *testing.T) {
	job := statusTestJob(7, "label", map[string]any{
		"Stashed": map[string]any{"enqueue_at": statusTestTime},
	})
	data := statusTestPayload(t, map[string]any{"7": job}, map[string]any{})
	parsed, err := ParseStatus(data, FixtureVersion)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 1 || parsed[0].State != protocol.StateUnknown {
		t.Fatalf("scheduled Stashed row was treated as inert: %+v", parsed)
	}
}

func TestParseStatusRejectsInvalidScheduledStashedTimestamp(t *testing.T) {
	job := statusTestJob(7, "label", map[string]any{
		"Stashed": map[string]any{"enqueue_at": "not-a-timestamp"},
	})
	data := statusTestPayload(t, map[string]any{"7": job}, map[string]any{})
	if _, err := ParseStatus(data, FixtureVersion); !errors.Is(err, protocol.ErrUnknown) {
		t.Fatalf("invalid scheduled Stashed timestamp was accepted: %v", err)
	}
}

func TestParseStatusAcceptsAdditiveFields(t *testing.T) {
	job := statusTestJob(7, "label", map[string]any{
		"Queued": map[string]any{"enqueued_at": statusTestTime, "future_state_field": true},
	})
	job["future_job_field"] = map[string]any{"version": 2}
	data, err := json.Marshal(map[string]any{
		"tasks":   map[string]any{"7": job},
		"groups":  map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 1, "future_group_field": "ignored"}},
		"version": "pueue future",
		"future":  []string{"ignored"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ParseQueueSnapshot(data, "pueue future"); err != nil {
		t.Fatalf("additive supervisor fields were rejected: %v", err)
	}
}

func TestParseStatusRejectsUnknownLifecycleVariantAlongsideKnownState(t *testing.T) {
	state := map[string]any{
		"Done":    map[string]any{"enqueued_at": statusTestTime, "start": statusTestTime, "end": statusTestTime, "result": "Success"},
		"Aborted": map[string]any{"end": statusTestTime},
	}
	data := statusTestPayload(t, map[string]any{"7": statusTestJob(7, "label", state)}, map[string]any{})
	if _, err := ParseStatus(data, FixtureVersion); !errors.Is(err, protocol.ErrUnknown) {
		t.Fatalf("ambiguous lifecycle state was accepted: %v", err)
	}
}

func TestParseStatusAcceptsTaskResultVariants(t *testing.T) {
	results := map[string]any{
		"success":         "Success",
		"escaped_success": json.RawMessage(`"Succ\u0065ss"`),
		"killed":          "Killed",
		"errored":         "Errored",
		"dependency":      "DependencyFailed",
		"failed":          map[string]any{"Failed": int32(9)},
		"failed_to_spawn": map[string]any{"FailedToSpawn": "no executable"},
	}
	for name, result := range results {
		t.Run(name, func(t *testing.T) {
			state := map[string]any{"Done": map[string]any{"enqueued_at": statusTestTime, "start": statusTestTime, "end": statusTestTime, "result": result}}
			data := statusTestPayload(t, map[string]any{"7": statusTestJob(7, "label", state)}, map[string]any{})
			jobs, err := ParseStatus(data, FixtureVersion)
			if err != nil {
				t.Fatal(err)
			}
			if len(jobs) != 1 || jobs[0].Succeeded != (name == "success" || name == "escaped_success") {
				t.Fatalf("worker success was not distinguished from termination: %+v", jobs)
			}
		})
	}
}

func TestQueueSnapshotPreservesInspectionSchedulingFacts(t *testing.T) {
	job := statusTestJob(7, "inspection", map[string]any{"Queued": map[string]any{"enqueued_at": statusTestTime}})
	job["group"] = "inspection-root"
	data := statusTestPayload(t, map[string]any{"7": job}, map[string]any{
		"inspection-root": map[string]any{"status": "Running", "parallel_tasks": 1},
		"unrelated":       map[string]any{"status": "Paused", "parallel_tasks": 3},
	})
	snapshot, err := ParseQueueSnapshot(data, FixtureVersion)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Jobs) != 1 || snapshot.Jobs[0].Group != "inspection-root" || snapshot.Jobs[0].Succeeded {
		t.Fatalf("queued inspection facts changed: %+v", snapshot.Jobs)
	}
	if snapshot.Groups["inspection-root"] != (Group{Status: "Running", ParallelTasks: 1}) || snapshot.Groups["unrelated"] != (Group{Status: "Paused", ParallelTasks: 3}) {
		t.Fatalf("queue settings were lost: %+v", snapshot.Groups)
	}
}

func TestParseStatusRejectsMalformedRowsButAcceptsObservedVersion(t *testing.T) {
	validJob := statusTestJob(7, "label", map[string]any{"Queued": map[string]any{"enqueued_at": statusTestTime}})
	valid := statusTestPayload(t, map[string]any{"7": validJob}, map[string]any{})
	cases := map[string][]byte{
		"wrong version":       valid,
		"missing tasks":       []byte(`{"groups":{}}`),
		"missing row field":   statusTestPayload(t, map[string]any{"7": map[string]any{"id": 7}}, map[string]any{}),
		"null row":            statusTestPayload(t, map[string]any{"7": nil}, map[string]any{}),
		"negative map id":     statusTestPayload(t, map[string]any{"-1": validJob}, map[string]any{}),
		"overflow map id":     statusTestPayload(t, map[string]any{"9223372036854775808": validJob}, map[string]any{}),
		"leading zero map id": statusTestPayload(t, map[string]any{"07": validJob}, map[string]any{}),
		"negative row id":     statusTestPayload(t, map[string]any{"7": statusTestJob(-1, "label", map[string]any{"Queued": map[string]any{"enqueued_at": statusTestTime}})}, map[string]any{}),
		"wrong row id":        statusTestPayload(t, map[string]any{"7": statusTestJob(8, "label", map[string]any{"Queued": map[string]any{"enqueued_at": statusTestTime}})}, map[string]any{}),
		"unknown state":       statusTestPayload(t, map[string]any{"7": statusTestJob(7, "label", map[string]any{"Unknown": nil})}, map[string]any{}),
		"null state":          statusTestPayload(t, map[string]any{"7": statusTestJob(7, "label", nil)}, map[string]any{}),
		"bad timestamp":       statusTestPayload(t, map[string]any{"7": statusTestJob(7, "label", map[string]any{"Queued": map[string]any{"enqueued_at": "later"}})}, map[string]any{}),
		"bad group":           statusTestPayload(t, map[string]any{"7": validJob}, map[string]any{"default": map[string]any{"status": "Unknown", "parallel_tasks": uint64(1)}}),
		"priority overflow":   statusPayloadWithPriorityOverflow(t),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			version := FixtureVersion
			if name == "wrong version" {
				version = "4.0.3"
			}
			_, err := ParseStatus(data, version)
			if name == "wrong version" {
				if err != nil {
					t.Fatalf("valid status was rejected for a different observed version: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("malformed status accepted")
			} else if !errors.Is(err, protocol.ErrUnknown) {
				t.Fatalf("malformed status did not remain unknown: %v", err)
			}
		})
	}
}

func statusPayloadWithPriorityOverflow(t *testing.T) []byte {
	t.Helper()
	job := statusTestJob(7, "label", map[string]any{"Queued": map[string]any{"enqueued_at": statusTestTime}})
	job["priority"] = int64(2147483648)
	return statusTestPayload(t, map[string]any{"7": job}, map[string]any{})
}

func TestParseStatusRejectsDuplicateKeysAndRows(t *testing.T) {
	duplicateField := `{"tasks":{"7":{"id":7,"created_at":"` + statusTestTime + `","original_command":"x","command":"x","path":"/tmp","envs":{},"group":"default","dependencies":[],"priority":0,"label":"label","status":{"Queued":{"enqueued_at":"` + statusTestTime + `"}},"label":"other"}},"groups":{}}`
	if _, err := ParseStatus([]byte(duplicateField), FixtureVersion); err == nil {
		t.Fatal("duplicate field accepted")
	}
	duplicateCase := `{"tasks":{"7":{"id":7,"created_at":"` + statusTestTime + `","original_command":"x","command":"x","path":"/tmp","envs":{},"group":"default","dependencies":[],"priority":0,"label":"label","LABEL":"other","status":{"Queued":{"enqueued_at":"` + statusTestTime + `"}}}},"groups":{}}`
	if _, err := ParseStatus([]byte(duplicateCase), FixtureVersion); err == nil {
		t.Fatal("case-folded duplicate field accepted")
	}
	duplicateRows := `{"tasks":{"7":{"id":7,"created_at":"` + statusTestTime + `","original_command":"x","command":"x","path":"/tmp","envs":{},"group":"default","dependencies":[],"priority":0,"label":"label","status":{"Queued":{"enqueued_at":"` + statusTestTime + `"}}},"8":{"id":7,"created_at":"` + statusTestTime + `","original_command":"x","command":"x","path":"/tmp","envs":{},"group":"default","dependencies":[],"priority":0,"label":"label","status":{"Queued":{"enqueued_at":"` + statusTestTime + `"}}}},"groups":{}}`
	if _, err := ParseStatus([]byte(duplicateRows), FixtureVersion); err == nil {
		t.Fatal("reused task ID accepted")
	}
}
