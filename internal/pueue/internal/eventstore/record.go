package eventstore

import (
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/eventcodec"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func WriteTicket(base string, id int64) error {
	directory, err := ensurePrivateTerminalEventDirectory(base, TicketDir)
	if err != nil {
		return err
	}
	path, err := privateTerminalEventPath(base, TicketDir, id)
	if err != nil {
		return err
	}
	data, err := eventcodec.EncodeTicket(id)
	if err != nil {
		return err
	}
	return recordfile.Publish(directory, path, data)
}

func ReadTicket(base string, id int64) (bool, error) {
	path, err := privateTerminalEventPath(base, TicketDir, id)
	if err != nil {
		return false, err
	}
	data, err := recordfile.Read(path, protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return eventcodec.ValidateTicket(data, id)
}

func Write(base string, id int64, succeeded bool) error {
	directory, err := ensurePrivateTerminalEventDirectory(base, RecordDir)
	if err != nil {
		return err
	}
	path, err := privateTerminalEventPath(base, RecordDir, id)
	if err != nil {
		return err
	}
	data, err := eventcodec.Encode(id, succeeded)
	if err != nil {
		return err
	}
	return recordfile.Publish(directory, path, data)
}

func Read(base string, id int64) (protocol.TerminalEvent, bool, error) {
	path, err := privateTerminalEventPath(base, RecordDir, id)
	if err != nil {
		return protocol.TerminalEvent{}, false, err
	}
	data, err := recordfile.Read(path, protocol.MaxControlBytes)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return protocol.TerminalEvent{}, false, nil
	}
	if err != nil {
		return protocol.TerminalEvent{}, false, err
	}
	return eventcodec.Decode(data, id)
}

func removeTerminalEventRecord(base, directory string, id int64) (bool, error) {
	path, err := privateTerminalEventPath(base, directory, id)
	if err != nil {
		return false, err
	}
	if err = os.Remove(path); prooferr.DecisionIs(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, nil
}
