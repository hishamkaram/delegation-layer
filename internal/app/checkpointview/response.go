package checkpointview

import (
	"fmt"
	"strings"

	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"
)

// Response is one checkpoint command's projection. ID is the
// acknowledged or authenticated creation; OperationID names only an
// acknowledged or authenticated registered removal attempt. Both survive a
// later unreadable description, which is then omitted rather than zeroed.
// Current.Removal is the latest attempt; Operation is the selected one.
type Response struct {
	ID          string                                              `json:"id,omitempty"`
	OperationID string                                              `json:"operation_id,omitempty"`
	Current     *checkpointdescription.CheckpointDescription        `json:"current,omitempty"`
	Operation   *checkpointdescription.CheckpointRemovalDescription `json:"operation,omitempty"`
	ReasonCode  string                                              `json:"reason_code,omitempty"`
	NextAction  string                                              `json:"next_action,omitempty"`
}

func WriteHuman(output *strings.Builder, checkpoint *Response, entries *[]checkpointdescription.CheckpointDescription, cursor string) {
	if checkpoint != nil {
		writeHumanCheckpointAction(output, *checkpoint)
		if checkpoint.Current != nil {
			writeHumanCheckpoint(output, *checkpoint.Current)
		}
		if checkpoint.Operation != nil {
			writeHumanCheckpointRemoval(output, "selected", *checkpoint.Operation)
		}
	}
	if entries != nil {
		for _, item := range *entries {
			writeHumanCheckpoint(output, item)
		}
	}
	if cursor != "" {
		fmt.Fprintf(output, "checkpoint_cursor=%s\n", cursor)
	}
}

func writeHumanCheckpointAction(output *strings.Builder, checkpoint Response) {
	fields := []struct{ name, value string }{
		{"id", checkpoint.ID},
		{"operation_id", checkpoint.OperationID},
		{"reason_code", checkpoint.ReasonCode},
		{"next_action", checkpoint.NextAction},
	}
	output.WriteString("checkpoint_command")
	for _, field := range fields {
		if field.value != "" {
			fmt.Fprintf(output, " %s=%s", field.name, field.value)
		}
	}
	output.WriteByte('\n')
}

func writeHumanCheckpoint(output *strings.Builder, checkpoint checkpointdescription.CheckpointDescription) {
	fmt.Fprintf(output, "checkpoint=%s selection=%s state=%s usable=%t", checkpoint.ID, checkpoint.Selection, checkpoint.State, checkpoint.Usable)
	fields := []struct{ name, value string }{
		{"reason_code", checkpoint.ReasonCode},
		{"workspace", checkpoint.WorkspaceID},
		{"commit", checkpoint.CommitOID},
		{"ref", checkpoint.SnapshotRef},
	}
	for _, field := range fields {
		if field.value != "" {
			fmt.Fprintf(output, " %s=%s", field.name, field.value)
		}
	}
	if checkpoint.Cwd != "" {
		fmt.Fprintf(output, " cwd=%q", checkpoint.Cwd)
	}
	output.WriteByte('\n')
	if checkpoint.Removal != nil {
		writeHumanCheckpointRemoval(output, "latest", *checkpoint.Removal)
	}
}

func writeHumanCheckpointRemoval(output *strings.Builder, role string, removal checkpointdescription.CheckpointRemovalDescription) {
	fmt.Fprintf(output, "checkpoint_removal %s operation_id=%s attempts=%d state=%s", role, removal.OperationID, removal.Attempts, removal.State)
	if removal.ReasonCode != "" {
		fmt.Fprintf(output, " reason_code=%s", removal.ReasonCode)
	}
	output.WriteByte('\n')
}
