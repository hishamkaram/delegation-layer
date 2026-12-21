package eventcodec

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// ticketRecord classifies one live numeric ID for callback publication.
// Cleanup clears it only after removing the authorized terminal row. Every
// new submission retains the ticket and resets the reused ID's event before
// enqueue because the callback surface has no per-submission token.
type ticketRecord struct {
	SchemaVersion int   `json:"schema_version"`
	NumericTaskID int64 `json:"numeric_task_id"`
}

func Name(id int64) (string, error) {
	if id < 0 {
		return "", protocol.ErrUnknown
	}
	return strconv.FormatInt(id, 10) + ".json", nil
}

func ID(name string) (int64, error) {
	const suffix = ".json"
	if !strings.HasSuffix(name, suffix) {
		return 0, fmt.Errorf("%w: invalid private terminal event entry %q", protocol.ErrBinding, name)
	}
	id, err := strconv.ParseInt(strings.TrimSuffix(name, suffix), 10, 64)
	if err != nil || id < 0 || strconv.FormatInt(id, 10)+suffix != name {
		return 0, fmt.Errorf("%w: invalid private terminal event entry %q", protocol.ErrBinding, name)
	}
	return id, nil
}

func EncodeTicket(id int64) ([]byte, error) {
	return controlrecord.MarshalCanonical(ticketRecord{SchemaVersion: task.SchemaVersion, NumericTaskID: id})
}

func ValidateTicket(data []byte, id int64) (bool, error) {
	var ticket ticketRecord
	if err := controlrecord.DecodeStrict(data, &ticket); err != nil || ticket.SchemaVersion != task.SchemaVersion || ticket.NumericTaskID != id {
		return false, protocol.ErrBinding
	}
	return true, nil
}

func Encode(id int64, succeeded bool) ([]byte, error) {
	return controlrecord.MarshalCanonical(protocol.TerminalEvent{SchemaVersion: task.SchemaVersion, NumericTaskID: id, Succeeded: succeeded})
}

func Decode(data []byte, id int64) (protocol.TerminalEvent, bool, error) {
	var event protocol.TerminalEvent
	if err := controlrecord.DecodeStrict(data, &event); err != nil || event.SchemaVersion != task.SchemaVersion || event.NumericTaskID != id {
		return protocol.TerminalEvent{}, false, protocol.ErrBinding
	}
	return event, true, nil
}
