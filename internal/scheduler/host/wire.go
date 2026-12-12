package host

import (
	"errors"
	"time"
)

// This DTO is a serialization boundary, never a second state owner. task's
// required-field codec expects structs to be JSON objects; native time.Time is
// a JSON string. Keep that representation explicit and parse it at the edge.
type wireStatus struct {
	State        string    `json:"state"`
	Epoch        string    `json:"epoch,omitempty"`
	Attempt      uint64    `json:"attempt,omitempty"`
	Ready        bool      `json:"ready"`
	Fault        bool      `json:"fault,omitempty"`
	NextRetryAt  string    `json:"next_retry_at,omitempty"`
	LastError    string    `json:"last_error,omitempty"`
	StopAccepted bool      `json:"stop_accepted"`
	Protocol     int       `json:"protocol"`
	BuildID      string    `json:"build_id,omitempty"`
	Host         Identity  `json:"host"`
	Child        *Identity `json:"child,omitempty"`
}

func statusWire(status Status) wireStatus {
	wire := wireStatus{
		State: status.State, Epoch: status.Epoch, Attempt: status.Attempt, Ready: status.HostReady, Fault: status.Fault,
		LastError: status.LastError, StopAccepted: status.StopAccepted, Protocol: status.Protocol,
		BuildID: status.BuildID, Host: status.Host, Child: status.Child,
	}
	if status.NextRetryAt != nil {
		wire.NextRetryAt = status.NextRetryAt.UTC().Format(time.RFC3339Nano)
	}
	return wire
}

func (wire wireStatus) value() (Status, error) {
	status := Status{
		State: wire.State, Epoch: wire.Epoch, Attempt: wire.Attempt, HostReady: wire.Ready, Fault: wire.Fault,
		LastError: wire.LastError, StopAccepted: wire.StopAccepted, Protocol: wire.Protocol,
		BuildID: wire.BuildID, Host: wire.Host, Child: wire.Child,
	}
	if wire.NextRetryAt != "" {
		instant, err := time.Parse(time.RFC3339Nano, wire.NextRetryAt)
		if err != nil {
			return Status{}, err
		}
		status.NextRetryAt = &instant
	}
	return status, nil
}

// wireRetention carries RetentionStatus; times are RFC 3339 strings.
type wireRetention struct {
	State     string            `json:"state"`
	OlderThan string            `json:"older_than,omitempty"`
	NextDueAt string            `json:"next_due_at,omitempty"`
	LastRun   *wireRetentionRun `json:"last_run,omitempty"`
}

type wireRetentionRun struct {
	StartedAt  string          `json:"started_at"`
	FinishedAt string          `json:"finished_at"`
	Cutoff     string          `json:"cutoff,omitempty"`
	Outcome    string          `json:"outcome"`
	ReasonCode string          `json:"reason_code,omitempty"`
	NextAction string          `json:"next_action,omitempty"`
	Counts     RetentionCounts `json:"counts"`
	Refusals   map[string]int  `json:"refusals,omitempty"`
}

type wireRetentionResponse struct {
	Status    wireStatus     `json:"status"`
	Accepted  bool           `json:"accepted"`
	Code      string         `json:"code,omitempty"`
	Retention *wireRetention `json:"retention,omitempty"`
}

func retentionWire(status RetentionStatus) *wireRetention {
	wire := &wireRetention{State: status.State, OlderThan: status.OlderThan}
	if status.NextDueAt != nil {
		wire.NextDueAt = wireTime(*status.NextDueAt)
	}
	if run := status.LastRun; run != nil {
		wire.LastRun = &wireRetentionRun{
			StartedAt: wireTime(run.StartedAt), FinishedAt: wireTime(run.FinishedAt), Outcome: run.Outcome,
			ReasonCode: run.ReasonCode, NextAction: run.NextAction, Counts: run.Counts, Refusals: run.Refusals,
		}
		if !run.Cutoff.IsZero() {
			wire.LastRun.Cutoff = wireTime(run.Cutoff)
		}
	}
	return wire
}

func wireTime(instant time.Time) string { return instant.UTC().Format(time.RFC3339Nano) }

func (wire wireRetention) value() (RetentionStatus, error) {
	status := RetentionStatus{State: wire.State, OlderThan: wire.OlderThan}
	var err error
	if wire.NextDueAt != "" {
		var due time.Time
		due, err = time.Parse(time.RFC3339Nano, wire.NextDueAt)
		status.NextDueAt = &due
	}
	if run := wire.LastRun; run != nil && err == nil {
		last := RetentionRun{Outcome: run.Outcome, ReasonCode: run.ReasonCode, NextAction: run.NextAction, Counts: run.Counts, Refusals: run.Refusals}
		var startErr, finishErr, cutoffErr error
		last.StartedAt, startErr = time.Parse(time.RFC3339Nano, run.StartedAt)
		last.FinishedAt, finishErr = time.Parse(time.RFC3339Nano, run.FinishedAt)
		if run.Cutoff != "" {
			last.Cutoff, cutoffErr = time.Parse(time.RFC3339Nano, run.Cutoff)
		}
		err = errors.Join(startErr, finishErr, cutoffErr)
		status.LastRun = &last
	}
	if err != nil || !validRetentionStatus(status) {
		return RetentionStatus{}, errors.Join(ErrRetentionInvalid, err)
	}
	return status, nil
}
