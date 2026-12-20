//go:build darwin

package pinwire

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

const (
	version  = 1
	maxFrame = 512
)

const (
	Probe    = "probe"
	Term     = "term"
	Kill     = "kill"
	Shutdown = "shutdown"
)

type processGroupPinRequest struct {
	Version   int    `json:"version"`
	Token     string `json:"token"`
	Operation string `json:"operation"`
	PID       int    `json:"pid"`
	PGID      int    `json:"pgid"`
}

type processGroupPinResponse struct {
	Version int  `json:"version"`
	OK      bool `json:"ok"`
}

func WriteRequest(connection io.Writer, token, operation string, pid int) error {
	msg := processGroupPinRequest{Version: version, Token: token, Operation: operation, PID: pid, PGID: pid}
	return json.NewEncoder(connection).Encode(msg)
}

func ReadResponse(connection io.Reader) (bool, error) {
	var result processGroupPinResponse
	if err := decodeFrame(connection, &result); err != nil {
		return false, err
	}
	return result.Version == version && result.OK, nil
}

func Acknowledge(connection io.Writer) error {
	return json.NewEncoder(connection).Encode(processGroupPinResponse{Version: version, OK: true})
}

func ReadOperation(connection io.Reader, token string, pid int) (string, error) {
	var request processGroupPinRequest
	if err := decodeFrame(connection, &request); err != nil {
		return "", err
	}
	if request.Version != version || request.Token != token || request.PID != pid || request.PGID != pid {
		return "", scopeerr.ErrInvalidRef
	}
	return request.Operation, nil
}

func decodeFrame[T any](reader io.Reader, value *T) error {
	limited := io.LimitReader(reader, maxFrame+1)
	buffered := bufio.NewReaderSize(limited, maxFrame+1)
	data, err := buffered.ReadBytes('\n')
	if err != nil {
		return err
	}
	if len(data) == 0 || len(data) > maxFrame {
		return scopeerr.ErrInvalidRef
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(value); err != nil {
		return err
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return scopeerr.ErrInvalidRef
	}
	return nil
}
