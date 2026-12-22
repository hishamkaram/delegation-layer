package wire

import (
	"errors"

	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

// A separate action keeps the original retention response readable by
// strict clients. An older host answers this action with invalid_control.
const RetentionV2Action = "retention-v2"

type RetentionV2Response struct {
	Status   Status                `json:"status"`
	Accepted bool                  `json:"accepted"`
	Code     string                `json:"code,omitempty"`
	Report   *RetentionObservation `json:"report,omitempty"`
}

type RetentionObservation struct {
	Source     hostretention.Source `json:"source"`
	Reason     string               `json:"reason,omitempty"`
	NextAction string               `json:"next_action,omitempty"`
	Retention  Retention            `json:"retention"`
}

func EncodeObservation(status hostretention.Status) *RetentionObservation {
	return &RetentionObservation{
		Source: status.Source, Reason: status.Reason, NextAction: status.NextAction,
		Retention: *EncodeRetention(status),
	}
}

func (report RetentionObservation) Value() (hostretention.Status, error) {
	status, err := report.Retention.decode()
	status.Source, status.Reason, status.NextAction = report.Source, report.Reason, report.NextAction
	if err != nil || !hostretention.ValidObservation(status) {
		return hostretention.Status{}, errors.Join(hostretention.ErrInvalid, err)
	}
	return status, nil
}
