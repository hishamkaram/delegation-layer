package taskrow

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/history"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/indexrecord"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/taskstate"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestTaskEntryDistinguishesAbsentObservationAndRetainedFaultedEvidence(t *testing.T) {
	row := history.Row{Identity: history.Identity{Kind: indexrecord.IndexLocal, TaskID: strings.Repeat("a", 32)}, Metadata: indexrecord.IndexMetadata{
		Provider: "claude:print", Model: "selected", Effort: "high", Cwd: "/chosen/work", WorkspaceID: "workspace", TeamID: "team", MemberID: "member",
		CreatedAtKnown: true, CreatedAt: time.Date(2026, 1, 2, 10, 0, 0, 0, time.FixedZone("fixture", 7*60*60)),
	}}
	entry := Entry(row)
	for _, cell := range entry.Cells[2:5] {
		if cell.Text != "not observed" || cell.Fault || cell.Role != ui.RoleNeutral {
			t.Fatalf("missing observation became an observed enum: %+v", entry.Cells)
		}
	}
	if entry.Cells[5].Text != "2026-01-02T03:00:00Z" || rowfixture.Fields(entry)["Identity/Created"] != "2026-01-02T03:00:00Z" {
		t.Fatalf("known creation instant was not retained in UTC: %+v", entry)
	}
	for field, value := range map[string]string{"Provider": "claude:print", "Requested model": "selected", "Requested effort": "high", "Working directory": "/chosen/work", "Workspace": "workspace", "Team/member": "team/member"} {
		if got := rowfixture.Fields(entry)["Request/context/"+field]; got != value {
			t.Fatalf("lost request/context %s: got %q want %q", field, got, value)
		}
	}
	row.Observation = &history.Observation{Admission: task.AdmissionUnknown, Liveness: task.LivenessUndetermined, Publication: task.PublicationPending, Status: "blocked", FailureCode: "fixture-failure", Source: "previous-evidence"}
	row.Fault = "metadata read unavailable"
	row.ObservationFault = "visible passive refresh unavailable; previous evidence retained"
	entry = Entry(row)
	wantCells := []ui.Cell{{Text: row.Handle(), Fault: true}, {Text: "claude:print"}, {Text: "not observed"}, {Text: "unknown", Fault: true}, {Text: "pending", Fault: true, Role: ui.RoleWarning}, {Text: "2026-01-02T03:00:00Z"}}
	if !slices.Equal(entry.Cells, wantCells) {
		t.Fatalf("retained observation was hidden or presented as fresh: %+v", entry.Cells)
	}
	fields := rowfixture.Fields(entry)
	for field, want := range map[string]string{"Evidence/Status": "blocked", "Evidence/Failure code": "fixture-failure", "Evidence/Source": "previous-evidence"} {
		if fields[field] != want {
			t.Fatalf("retained evidence lost %s: %+v", field, fields)
		}
	}
	if !strings.Contains(fields["Faults/limitations/Authority"], "no action authority") {
		t.Fatalf("retained evidence lost qualification: %+v", fields)
	}
	if got := rowfixture.Faults(entry); !slices.Equal(got, []string{row.Fault, row.ObservationFault}) {
		t.Fatalf("retained entry faults lost: %+v", got)
	}
}

func TestTaskDisplayRolesKeepLifecycleDimensionsIndependent(t *testing.T) {
	for _, tc := range []struct {
		name        string
		admission   task.Admission
		liveness    task.Liveness
		publication task.Publication
		roles       [3]ui.DisplayRole
	}{
		{"unknown", task.AdmissionUnknown, task.LivenessUndetermined, task.PublicationUnknown, [3]ui.DisplayRole{ui.RoleNeutral, ui.RoleNeutral, ui.RoleNeutral}},
		{"active", task.AdmissionAdmitted, task.LivenessRunning, task.PublicationPending, [3]ui.DisplayRole{ui.RolePositive, ui.RoleWarning, ui.RoleWarning}},
		{"ended committed", task.AdmissionAdmitted, task.LivenessEnded, task.PublicationCommitted, [3]ui.DisplayRole{ui.RolePositive, ui.RoleNeutral, ui.RolePositive}},
		{"rejected", task.AdmissionNotAdmitted, task.LivenessEnded, task.PublicationRejected, [3]ui.DisplayRole{ui.RoleNegative, ui.RoleNeutral, ui.RoleNegative}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := history.Row{Identity: history.Identity{Kind: indexrecord.IndexLocal, TaskID: strings.Repeat("a", 32)}, Metadata: indexrecord.IndexMetadata{Provider: "committed"}, Observation: &history.Observation{Admission: tc.admission, Liveness: tc.liveness, Publication: tc.publication}}
			entry := Entry(row)
			if entry.Cells[1].Role != ui.RoleNeutral {
				t.Fatal("arbitrary provider name received lifecycle meaning")
			}
			groupIndex := slices.IndexFunc(entry.Details, func(group ui.DetailGroup) bool { return group.Title == "Evidence" })
			if groupIndex < 0 {
				t.Fatal("evidence group missing")
			}
			evidence := entry.Details[groupIndex].Fields
			if len(evidence) < 3 {
				t.Fatal("lifecycle evidence fields missing")
			}
			if roles := [3]ui.DisplayRole{evidence[0].Role, evidence[1].Role, evidence[2].Role}; roles != tc.roles {
				t.Fatalf("detail roles %v; want %v", roles, tc.roles)
			}
			table := []ui.Cell{{Text: evidence[0].Value, Role: tc.roles[0]}, {Text: evidence[2].Value, Role: tc.roles[2]}}
			if !slices.Equal(entry.Cells[3:5], table) {
				t.Fatalf("table %+v differs from the details %+v", entry.Cells[3:5], table)
			}
		})
	}
}

func TestDetailsSayWhatAWorkingTaskDoes(t *testing.T) {
	row := history.Row{Identity: history.Identity{Kind: indexrecord.IndexLocal, TaskID: strings.Repeat("a", 32)}, Activity: &activity.State{Name: activity.Working, Detail: "command: ls"}}
	if got := rowfixture.Fields(Entry(row))["Now/Working on"]; got != "command: ls" {
		t.Fatalf("details say %q", got)
	}
}

// A failed refresh puts a two-cell mark before the lifecycle values it kept.
func TestColumnsShowEveryStateInFull(t *testing.T) {
	columns := Columns()
	for index, values := range map[int][]string{
		2: {"not observed", taskstate.Text(activity.WaitingForYou), "! " + taskstate.Text(activity.Unknown)},
		3: {"! not observed", "! " + task.AdmissionNotAdmitted.String(), "! " + task.AdmissionAdmitted.String()},
		4: {"! not observed", "! " + task.PublicationCommitted.String(), "! " + task.PublicationRejected.String()},
	} {
		for _, value := range values {
			if len(value) > columns[index].Width {
				t.Errorf("%s is %d wide and cuts %q", columns[index].Title, columns[index].Width, value)
			}
		}
	}
}
