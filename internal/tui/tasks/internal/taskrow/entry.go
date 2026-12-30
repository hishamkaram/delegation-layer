package taskrow

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/history"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

// Columns fits a 110-column terminal, and leaves room for the detail pane from
// 155. Liveness is in the details; the state says what a reader needs from it.
func Columns() []ui.Column {
	return []ui.Column{{Title: "Task ID", Width: 16}, {Title: "Provider", Width: 17}, {Title: "State", Width: 15}, {Title: "Admission", Width: 14}, {Title: "Publication", Width: 14}, {Title: "Created", Width: 20}}
}

func Entry(row history.Row) ui.Entry {
	m := row.Metadata
	created := "unknown"
	if m.CreatedAtKnown {
		created = m.CreatedAt.UTC().Format(time.RFC3339)
	}
	cells := []ui.Cell{{Text: row.Handle()}, {Text: m.Provider}, stateCell(row.Activity), {Text: "not observed"}, {Text: "not observed"}, {Text: created}}
	cells[0].Fault = row.Fault != ""
	for i := 3; i <= 4; i++ {
		cells[i].Fault = row.ObservationFault != ""
	}
	groups := []ui.DetailGroup{
		{Title: "Identity", Fields: []ui.DetailField{{Label: "Task", Value: row.Handle()}, {Label: "Created", Value: created}, {Label: "Remote device", Value: row.Device}}},
		{Title: "Request/context", Fields: []ui.DetailField{{Label: "Provider", Value: m.Provider}, {Label: "Requested model", Value: m.Model}, {Label: "Requested effort", Value: m.Effort}, {Label: "Working directory", Value: m.Cwd}, {Label: "Workspace", Value: m.WorkspaceID}, {Label: "Team/member", Value: m.TeamID + "/" + m.MemberID}}},
	}
	evidence := ui.DetailGroup{Title: "Evidence", Fields: []ui.DetailField{{Label: "Observation", Value: "not observed"}}}
	if observed := row.Observation; observed != nil {
		cells[3].Text, cells[4].Text = observed.Admission.String(), observed.Publication.String()
		cells[3].Role, cells[4].Role = admissionRole(observed.Admission), publicationRole(observed.Publication)
		// Current nonempty statuses are stop causes; publication carries committed/rejected outcomes.
		failureRole := ui.RoleNeutral
		if observed.Status != "" || observed.FailureCode != "" {
			failureRole = ui.RoleNegative
		}
		evidence.Fields = []ui.DetailField{{Label: "Admission", Value: cells[3].Text, Role: cells[3].Role}, {Label: "Liveness", Value: observed.Liveness.String(), Role: livenessRole(observed.Liveness)}, {Label: "Publication", Value: cells[4].Text, Role: cells[4].Role}, {Label: "Status", Value: observed.Status, Role: failureRole}, {Label: "Failure code", Value: observed.FailureCode, Role: failureRole}, {Label: "Observed", Value: observed.At.Format(time.RFC3339)}, {Label: "Source", Value: observed.Source}}
	}
	groups = append(groups, stateDetail(row.Activity), evidence)
	limitations := ui.DetailGroup{Title: "Faults/limitations"}
	for _, fault := range []string{row.Fault, row.ObservationFault} {
		if fault != "" {
			limitations.Fields = append(limitations.Fields, ui.DetailField{Label: "Fault", Value: fault, Role: ui.RoleNegative})
		}
	}
	limitations.Fields = append(limitations.Fields, ui.DetailField{Label: "Authority", Value: "Cached rows grant no action authority. Inspect explicitly for live status; collect explicitly to recover publication."})
	groups = append(groups, limitations)
	return ui.Entry{ID: row.Handle(), Title: row.Handle(), Cells: cells, Details: groups}
}

func stateCell(state *activity.State) ui.Cell {
	if state == nil {
		return ui.Cell{Text: "not observed"}
	}
	return ui.Cell{Text: stateText(state.Name), Role: stateRole(state.Name), Fault: state.Reason == activity.RecordsUnreadable}
}

func stateDetail(state *activity.State) ui.DetailGroup {
	cell := stateCell(state)
	group := ui.DetailGroup{Title: "Now", Fields: []ui.DetailField{{Label: "State", Value: cell.Text, Role: cell.Role}}}
	if state == nil {
		return group
	}
	if state.Detail != "" {
		group.Fields = append(group.Fields, ui.DetailField{Label: "Working on", Value: state.Detail})
	}
	if state.Reason != "" {
		group.Fields = append(group.Fields, ui.DetailField{Label: "Reason", Value: string(state.Reason)})
	}
	if state.LastOutputAt != "" {
		group.Fields = append(group.Fields, ui.DetailField{Label: "Last output", Value: state.LastOutputAt})
	}
	return group
}

func stateText(name activity.Name) string {
	if name == activity.WaitingForYou {
		return "waiting for you"
	}
	return string(name)
}

func stateRole(name activity.Name) ui.DisplayRole {
	switch name {
	case activity.WaitingForYou:
		return ui.RoleWarning
	case activity.Working:
		return ui.RolePositive
	case activity.Queued, activity.Starting, activity.Finishing, activity.Ended, activity.Unknown:
		return ui.RoleNeutral
	}
	return ui.RoleNeutral
}

func admissionRole(value task.Admission) ui.DisplayRole {
	switch value {
	case task.AdmissionAdmitted:
		return ui.RolePositive
	case task.AdmissionNotAdmitted:
		return ui.RoleNegative
	case task.AdmissionUnknown:
		return ui.RoleNeutral
	}
	return ui.RoleNeutral
}

func livenessRole(value task.Liveness) ui.DisplayRole {
	switch value {
	case task.LivenessRunning:
		return ui.RoleWarning
	case task.LivenessEnded, task.LivenessUndetermined:
		return ui.RoleNeutral
	}
	return ui.RoleNeutral
}

func publicationRole(value task.Publication) ui.DisplayRole {
	switch value {
	case task.PublicationCommitted:
		return ui.RolePositive
	case task.PublicationRejected:
		return ui.RoleNegative
	case task.PublicationPending:
		return ui.RoleWarning
	case task.PublicationUnknown:
		return ui.RoleNeutral
	}
	return ui.RoleNeutral
}
