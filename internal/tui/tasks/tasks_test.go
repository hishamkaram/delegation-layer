package tasks

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/history"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/indexrecord"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestTaskUnavailableHistoryKeepsExactIDActionsWithoutDuplicates(t *testing.T) {
	section := NewSection(nil, app.Arguments{Values: commandinput.Values{Root: t.TempDir()}}, t.TempDir(), nil)
	page, err := section.Load(t.Context(), ui.PageRequest{})
	if err != nil || !strings.Contains(page.Summary, "You can still act on a task by its ID") || len(page.Entries) != 0 || len(page.Actions) != 0 || len(page.Columns) != 0 {
		t.Fatalf("degraded history misrepresented global results: %+v, %v", page, err)
	}
	found := map[string]bool{}
	for _, action := range section.Actions {
		if found[action.ID] {
			t.Fatalf("duplicate global action: %s", action.ID)
		}
		found[action.ID] = true
	}
	if !found["task-status"] || !found["task-collect"] || !found["task-cancel"] {
		t.Fatal("history failure hid independent exact-ID controls")
	}
}

func TestTaskEntryPreservesIndependentEvidenceAndUnsupportedRemoteActions(t *testing.T) {
	v := views{base: app.Arguments{Values: commandinput.Values{Root: t.TempDir()}}}
	row := history.Row{
		Identity: history.Identity{Kind: indexrecord.IndexRemote, TaskID: strings.Repeat("a", 32)}, Metadata: indexrecord.IndexMetadata{Provider: "fixture:test"},
		Observation: &history.Observation{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Admission: task.AdmissionAdmitted, Liveness: task.LivenessUndetermined, Publication: task.PublicationCommitted, Source: "origin-cache"},
	}
	entry := v.entry(row)
	want := map[string]string{"Identity/Created": "unknown", "Evidence/Admission": "admitted", "Evidence/Liveness": "undetermined", "Evidence/Publication": "committed", "Evidence/Source": "origin-cache"}
	for field, value := range want {
		if got := rowfixture.Fields(entry)[field]; got != value {
			t.Fatalf("lost evidence %s: got %q, want %q", field, got, value)
		}
	}
	wantCells := []ui.Cell{{Text: row.Handle()}, {Text: "fixture:test"}, {Text: "not observed"}, {Text: "admitted", Role: ui.RolePositive}, {Text: "committed", Role: ui.RolePositive}, {Text: "unknown"}}
	if !slices.Equal(entry.Cells, wantCells) {
		t.Fatalf("table merged independent evidence: %+v", entry.Cells)
	}
	if entry.ID != row.Handle() || rowfixture.Fields(entry)["Identity/Task"] != row.Handle() || entry.Detail != "" {
		t.Fatalf("task identity or structured detail authority changed: %+v", entry)
	}
	for _, action := range entry.Actions {
		if (action.ID == "task-continue" || action.ID == "task-recheck") && action.Disabled == "" {
			t.Fatalf("unsupported remote action enabled: %s", action.ID)
		}
		if action.ID == "task-status" && action.Kind != session.Effect {
			t.Fatal("write-capable Inspect was classified as a cancellable passive read")
		}
	}
}

func TestOnlyALocalTaskIsAnsweredInItsConversation(t *testing.T) {
	v := views{base: app.Arguments{Values: commandinput.Values{Root: t.TempDir()}}}
	id := strings.Repeat("a", 32)
	for kind, want := range map[indexrecord.IndexKind]struct {
		conversation string
		actions      []string
	}{indexrecord.IndexLocal: {conversation: id}, indexrecord.IndexRemote: {actions: []string{"task-reply", "task-steer"}}} {
		entry := v.entry(history.Row{Identity: history.Identity{Kind: kind, TaskID: id}})
		var actions []string
		for _, action := range entry.Actions {
			if action.ID == "task-reply" || action.ID == "task-steer" {
				actions = append(actions, action.ID)
			}
		}
		if entry.Conversation != want.conversation || !slices.Equal(actions, want.actions) {
			t.Errorf("a %s row opens %q and has %v", kind, entry.Conversation, actions)
		}
	}
}
