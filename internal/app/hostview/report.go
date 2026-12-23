package hostview

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	hostinstallation "github.com/hishamkaram/delegation-layer/internal/scheduler/host/installation"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

// Response is an observation of the host, separate from saved
// definitions and from the outcomes of tasks it admits.
type Response struct {
	State        string                   `json:"state"`
	HostReady    bool                     `json:"host_ready"`
	Health       *hostinstallation.Health `json:"health,omitempty"`
	Epoch        string                   `json:"epoch,omitempty"`
	Attempt      uint64                   `json:"attempt,omitempty"`
	Ready        bool                     `json:"ready"`
	Fault        bool                     `json:"fault,omitempty"`
	NextRetryAt  *time.Time               `json:"next_retry_at,omitempty"`
	LastError    string                   `json:"last_error,omitempty"`
	NextAction   string                   `json:"next_action,omitempty"`
	ServeCommand []string                 `json:"serve_command,omitempty"`
	StopAccepted *bool                    `json:"stop_accepted,omitempty"`
	// Retention is the live host's automatic-retention report.
	Retention *hostretention.Status `json:"retention,omitempty"`
}

func WriteHuman(output *strings.Builder, observed *Response) {
	if observed == nil {
		return
	}
	fmt.Fprintf(output, "scheduler state=%s host_ready=%t ready=%t", observed.State, observed.HostReady, observed.Ready)
	if observed.Health != nil {
		fmt.Fprintf(output, " health=%s", observed.Health.State)
		if observed.Health.Reason != "" {
			fmt.Fprintf(output, " health_reason=%s", observed.Health.Reason)
		}
	}
	if observed.NextAction != "" {
		fmt.Fprintf(output, " next_action=%s", observed.NextAction)
	}
	if observed.NextRetryAt != nil {
		fmt.Fprintf(output, " next_retry_at=%s", observed.NextRetryAt.Format(time.RFC3339Nano))
	}
	output.WriteByte('\n')
	writeHumanSchedulerRetention(output, observed.Retention)
	if len(observed.ServeCommand) > 0 {
		// JSON argv preserves spaces and shell metacharacters without pretending
		// that an unquoted command string is safe to paste into a shell.
		command, err := json.Marshal(observed.ServeCommand)
		if err != nil {
			fmt.Fprintln(output, "start the scheduler from an independent terminal")
			return
		}
		fmt.Fprintf(output, "run independently (argv): %s\n", command)
	}
}

func writeHumanSchedulerRetention(output *strings.Builder, retention *hostretention.Status) {
	if retention == nil {
		return
	}
	fmt.Fprintf(output, "retention state=%s", retention.State)
	if retention.Source != "" {
		fmt.Fprintf(output, " source=%s", retention.Source)
	}
	if retention.Reason != "" {
		fmt.Fprintf(output, " reason=%s", retention.Reason)
	}
	if retention.NextAction != "" {
		fmt.Fprintf(output, " next_action=%s", retention.NextAction)
	}
	if retention.OlderThan != "" {
		fmt.Fprintf(output, " older_than=%s", retention.OlderThan)
	}
	if retention.NextDueAt != nil {
		fmt.Fprintf(output, " next_due_at=%s", retention.NextDueAt.Format(time.RFC3339Nano))
	}
	if run := retention.LastRun; run != nil {
		fmt.Fprintf(output, " last_outcome=%s last_finished_at=%s retired=%d reclaimed=%d refused=%d cleanup_pending=%d faulted=%d",
			run.Outcome, run.FinishedAt.Format(time.RFC3339Nano), run.Counts.Retired, run.Counts.Reclaimed, run.Counts.Refused, run.Counts.CleanupPending, run.Counts.Faulted)
		if run.ReasonCode != "" {
			fmt.Fprintf(output, " reason_code=%s", run.ReasonCode)
		}
		if run.NextAction != "" {
			fmt.Fprintf(output, " last_next_action=%s", run.NextAction)
		}
		if retention.Source != "" {
			fmt.Fprintf(output, " examined=%d eligible=%d", run.Counts.Examined, run.Counts.Eligible)
		}
	}
	output.WriteByte('\n')
}
