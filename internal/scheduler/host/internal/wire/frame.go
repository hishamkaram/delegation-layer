// Package wire owns the bounded scheduler host frames and their canonical encoding.
package wire

import (
	"bufio"
	"errors"
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/installation"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
)

const maxFrameSize = 16 * 1024

// ReturnAction carries the rollback operation only after a failed transfer.
// Existing actions keep their original request and response formats.
const ReturnAction = "upgrade-return"

// BuildID echoes any historical subject data; it is never a program digest
// computed or required by the current child. Full frame confirmation remains exact.
type Child struct {
	Kind     string            `json:"kind"`
	Protocol int               `json:"protocol"`
	RootID   string            `json:"root_id"`
	Epoch    string            `json:"epoch"`
	Attempt  uint64            `json:"attempt"`
	BuildID  string            `json:"build_id,omitempty"`
	Host     protocol.Identity `json:"host"`
	Child    protocol.Identity `json:"child"`
}

type Request struct {
	Protocol  int               `json:"protocol"`
	RootID    string            `json:"root_id"`
	Epoch     string            `json:"epoch"`
	Host      protocol.Identity `json:"host"`
	Client    protocol.Identity `json:"client"`
	BuildID   string            `json:"build_id,omitempty"`
	Action    string            `json:"action"`
	Operation string            `json:"operation,omitempty"`
}

type Response struct {
	Status   Status `json:"status"`
	Accepted bool   `json:"accepted"`
	Code     string `json:"code,omitempty"`
	// Configuration is returned only to an authenticated upgrade-check.
	Executable         string `json:"executable,omitempty"`
	PueueConfig        string `json:"pueue_config,omitempty"`
	RetentionOlderThan string `json:"retention_older_than,omitempty"`
}

type HealthResponse struct {
	Status   Status               `json:"status"`
	Accepted bool                 `json:"accepted"`
	Code     string               `json:"code,omitempty"`
	Health   *installation.Health `json:"health,omitempty"`
}

// Reply is the exact set of control replies accepted by a client.
type Reply interface {
	Response | HealthResponse | RetentionResponse | RetentionV2Response
}

type frame interface{ Child | Request | Reply }

func Read[T frame](input *bufio.Reader, frame *T) error {
	var data []byte
	for len(data) <= maxFrameSize {
		part, err := input.ReadSlice('\n')
		data = append(data, part...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return err
		}
		if len(data) > maxFrameSize {
			break
		}
		return controlrecord.DecodeStrict(data, frame)
	}
	return fmt.Errorf("%w: oversized host frame", controlrecord.ErrControlRecordTooBig)
}

func Write[T frame](writer io.Writer, frame T) error {
	data, err := controlrecord.MarshalCanonical(frame)
	if err != nil {
		return err
	}
	if len(data) > maxFrameSize {
		return controlrecord.ErrControlRecordTooBig
	}
	_, err = writer.Write(data)
	return err
}
