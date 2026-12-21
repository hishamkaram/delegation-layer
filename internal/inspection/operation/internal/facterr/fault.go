package facterr

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Evidence(id, name, reason string, cause error) error {
	var existing *controlfact.ControlFactError
	if errors.As(cause, &existing) {
		return cause
	}
	return &controlfact.ControlFactError{ResourceKind: "inspection", ResourceID: id, FactKind: "evidence", Name: name, ReasonCode: reason, NextAction: "stop_and_report", Cause: cause}
}

func Native(id, name string, cause error) error {
	if prooferr.AllErrorCauses(cause, func(err error) bool {
		return errors.Is(err, task.ErrLockBusy) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
	}) {
		return cause
	}
	return Evidence(id, name, "native_observation_failed", cause)
}
