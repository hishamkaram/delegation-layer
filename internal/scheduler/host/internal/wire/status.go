package wire

import (
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/installation"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

// This DTO is a serialization boundary, never a second state owner. controlrecord's
// required-field codec expects structs to be JSON objects; native time.Time is
// a JSON string. Keep that representation explicit and parse it at the edge.
type Status struct {
	State        string             `json:"state"`
	Epoch        string             `json:"epoch,omitempty"`
	Attempt      uint64             `json:"attempt,omitempty"`
	Ready        bool               `json:"ready"`
	Fault        bool               `json:"fault,omitempty"`
	NextRetryAt  string             `json:"next_retry_at,omitempty"`
	LastError    string             `json:"last_error,omitempty"`
	StopAccepted bool               `json:"stop_accepted"`
	Protocol     int                `json:"protocol"`
	BuildID      string             `json:"build_id,omitempty"`
	Host         protocol.Identity  `json:"host"`
	Child        *protocol.Identity `json:"child,omitempty"`
}

func EncodeStatus(status protocol.Status) Status {
	wire := Status{
		State: status.State, Epoch: status.Epoch, Attempt: status.Attempt, Ready: status.HostReady, Fault: status.Fault,
		LastError: status.LastError, StopAccepted: status.StopAccepted, Protocol: status.Protocol,
		BuildID: status.BuildID, Host: status.Host, Child: status.Child,
	}
	if status.NextRetryAt != nil {
		wire.NextRetryAt = status.NextRetryAt.UTC().Format(time.RFC3339Nano)
	}
	return wire
}

func (wire Status) Value() (protocol.Status, error) {
	status := protocol.Status{
		State: wire.State, Epoch: wire.Epoch, Attempt: wire.Attempt, HostReady: wire.Ready, Fault: wire.Fault,
		LastError: wire.LastError, StopAccepted: wire.StopAccepted, Protocol: wire.Protocol,
		BuildID: wire.BuildID, Host: wire.Host, Child: wire.Child,
	}
	if wire.NextRetryAt != "" {
		instant, err := time.Parse(time.RFC3339Nano, wire.NextRetryAt)
		if err != nil {
			return protocol.Status{}, err
		}
		status.NextRetryAt = &instant
	}
	return status, nil
}

// Retention carries retention.Status; times are RFC 3339 strings.
type Retention struct {
	State     string        `json:"state"`
	OlderThan string        `json:"older_than,omitempty"`
	NextDueAt string        `json:"next_due_at,omitempty"`
	LastRun   *RetentionRun `json:"last_run,omitempty"`
}

type RetentionRun struct {
	StartedAt  string               `json:"started_at"`
	FinishedAt string               `json:"finished_at"`
	Cutoff     string               `json:"cutoff,omitempty"`
	Outcome    string               `json:"outcome"`
	ReasonCode string               `json:"reason_code,omitempty"`
	NextAction string               `json:"next_action,omitempty"`
	Counts     hostretention.Counts `json:"counts"`
	Refusals   map[string]int       `json:"refusals,omitempty"`
}

type RetentionResponse struct {
	Status    Status     `json:"status"`
	Accepted  bool       `json:"accepted"`
	Code      string     `json:"code,omitempty"`
	Retention *Retention `json:"retention,omitempty"`
}

func EncodeRetention(status hostretention.Status) *Retention {
	wire := &Retention{State: status.State, OlderThan: status.OlderThan}
	if status.NextDueAt != nil {
		wire.NextDueAt = wireTime(*status.NextDueAt)
	}
	if run := status.LastRun; run != nil {
		wire.LastRun = &RetentionRun{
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

func (wire Retention) Value() (hostretention.Status, error) {
	status, err := wire.decode()
	if err != nil || !hostretention.Valid(status) {
		return hostretention.Status{}, errors.Join(hostretention.ErrInvalid, err)
	}
	return status, nil
}

func (wire Retention) decode() (hostretention.Status, error) {
	status := hostretention.Status{State: wire.State, OlderThan: wire.OlderThan}
	var err error
	if wire.NextDueAt != "" {
		var due time.Time
		due, err = time.Parse(time.RFC3339Nano, wire.NextDueAt)
		status.NextDueAt = &due
	}
	if run := wire.LastRun; run != nil && err == nil {
		status.LastRun, err = run.Value()
	}
	return status, err
}

// Value parses a run without requiring a retention age. Each reader applies
// its own version's validation after decoding the timestamps.
func (run RetentionRun) Value() (*hostretention.Run, error) {
	last := hostretention.Run{Outcome: run.Outcome, ReasonCode: run.ReasonCode, NextAction: run.NextAction, Counts: run.Counts, Refusals: run.Refusals}
	var startErr, finishErr, cutoffErr error
	last.StartedAt, startErr = time.Parse(time.RFC3339Nano, run.StartedAt)
	last.FinishedAt, finishErr = time.Parse(time.RFC3339Nano, run.FinishedAt)
	if run.Cutoff != "" {
		last.Cutoff, cutoffErr = time.Parse(time.RFC3339Nano, run.Cutoff)
	}
	return &last, errors.Join(startErr, finishErr, cutoffErr)
}

func DecodeHealth(response HealthResponse) (installation.Health, error) {
	if response.Code == "invalid_control" {
		return installation.Health{State: "unsupported", Reason: "installation_health_unsupported"}, nil
	}
	if response.Health == nil {
		return installation.Health{State: "unknown", Reason: "installation_health_missing"}, nil
	}
	health := *response.Health
	if !installation.Valid(health) {
		return installation.Health{State: "unknown", Reason: "installation_health_invalid"}, protocol.ErrIdentity
	}
	return health, nil
}
