package remoteexit

import (
	"encoding/json"
	"errors"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands"
	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func Code(command string, report remotecommands.Report, err error) int {
	if err != nil {
		return failure(command, report, err)
	}
	if report.Remote != nil && len(report.Remote.Envelope) > 0 {
		var envelope controlresponse.Envelope
		if decodeErr := json.Unmarshal(report.Remote.Envelope, &envelope); decodeErr != nil {
			return 1
		}
		if envelope.Error != "" {
			return 1
		}
		if envelope.Publication == "rejected" {
			return 4
		}
		if command == "collect" && envelope.Outcome == nil {
			return 3
		}
	}
	return 0
}

func failure(command string, report remotecommands.Report, err error) int {
	if command == "logs" || report.Usage != nil || report.Retirement != nil {
		if prooferr.AllErrorCauses(err, func(leaf error) bool { return connretry.Transient(leaf) || errors.Is(leaf, task.ErrLockBusy) }) {
			return 3
		}
		return 1
	}
	if connretry.Transient(err) || errors.Is(err, remoteprotocol.ErrAcceptanceUnknown) {
		return 3
	}
	return 1
}
