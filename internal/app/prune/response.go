package prune

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

const RetentionBusy = "retention_busy"

// Response reports one prune invocation. Counts are this
// invocation's observations; byte totals are logical sizes, never freed space.
type Response struct {
	Action              string         `json:"action"`
	Mode                string         `json:"mode"`
	Cutoff              string         `json:"cutoff"`
	Counts              Counts         `json:"counts"`
	Refusals            map[string]int `json:"refusals"`
	Bytes               Bytes          `json:"bytes"`
	QueueObservation    string         `json:"queue_observation"`
	ScheduleObservation string         `json:"schedule_observation"`
	Complete            bool           `json:"complete"`
	Interrupted         bool           `json:"interrupted"`
	NextAction          string         `json:"next_action,omitempty"`
	ReasonCode          string         `json:"reason_code,omitempty"`
	Faults              []Fault        `json:"faults,omitempty"`
	FaultsTruncated     bool           `json:"faults_truncated,omitempty"`
	CleanupPending      map[string]int `json:"cleanup_pending_reasons,omitempty"`
}

type Counts struct {
	Examined       int `json:"examined"`
	Eligible       int `json:"eligible"`
	Retired        int `json:"retired"`
	Reclaimed      int `json:"reclaimed"`
	CleanupPending int `json:"cleanup_pending"`
	Refused        int `json:"refused"`
	Faulted        int `json:"faulted"`
}

type Bytes struct {
	LogicalCandidates int64 `json:"logical_candidates"`
	LogicalRetired    int64 `json:"logical_retired"`
}

// Fault names one task or retention entry that could not be
// assessed or retired. It carries a stable code, never a private cause.
type Fault struct {
	TaskID     string `json:"task_id"`
	ReasonCode string `json:"reason_code"`
}

// pruneRefusalReasons lists refusal reasons in stable order for human output.
func pruneRefusalReasons(refusals map[string]int) []string {
	return slices.Sorted(maps.Keys(refusals))
}

func WriteHuman(output *strings.Builder, report *Response) {
	if report == nil {
		return
	}
	counts := report.Counts
	fmt.Fprintf(output, "prune mode=%s cutoff=%s complete=%t interrupted=%t examined=%d eligible=%d retired=%d reclaimed=%d cleanup_pending=%d refused=%d faulted=%d logical_candidate_bytes=%d logical_retired_bytes=%d queue=%s schedule=%s",
		report.Mode, report.Cutoff, report.Complete, report.Interrupted, counts.Examined, counts.Eligible, counts.Retired, counts.Reclaimed, counts.CleanupPending, counts.Refused, counts.Faulted, report.Bytes.LogicalCandidates, report.Bytes.LogicalRetired, report.QueueObservation, report.ScheduleObservation)
	if report.ReasonCode != "" {
		fmt.Fprintf(output, " reason_code=%s", report.ReasonCode)
	}
	if report.NextAction != "" {
		fmt.Fprintf(output, " next_action=%s", report.NextAction)
	}
	output.WriteByte('\n')
	if report.ReasonCode == RetentionBusy {
		output.WriteString("Another cleanup is running for this task history. Retry after it finishes.\n")
	}
	for _, reason := range pruneRefusalReasons(report.Refusals) {
		fmt.Fprintf(output, "refused reason=%s count=%d\n", reason, report.Refusals[reason])
	}
	for _, fault := range report.Faults {
		fmt.Fprintf(output, "fault task_id=%s reason_code=%s\n", fault.TaskID, fault.ReasonCode)
	}
}
