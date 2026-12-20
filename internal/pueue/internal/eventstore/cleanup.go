package eventstore

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Clear(base string, ids []int64) error {
	return removePrivateTerminalEventRecordsFromDirectories(base, ids, TicketDir, RecordDir)
}

// Register preserves a new ticket and removes only an older event for a reused ID.
func Register(base string, id int64) error {
	if err := WriteTicket(base, id); err != nil {
		return err
	}
	return removePrivateTerminalEventRecordsFromDirectories(base, []int64{id}, RecordDir)
}

func removePrivateTerminalEventRecordsFromDirectories(base string, ids []int64, directories ...string) error {
	changed := make(map[string]bool, 2)
	for _, id := range ids {
		if err := removePrivateTerminalEventRecordsForID(base, id, changed, directories); err != nil {
			return err
		}
	}
	return syncPrivateTerminalEventDirectories(base, changed)
}

func removePrivateTerminalEventRecordsForID(base string, id int64, changed map[string]bool, directories []string) error {
	if id < 0 {
		return protocol.ErrUnknown
	}
	for _, directory := range directories {
		if directory != TicketDir && directory != RecordDir {
			return protocol.ErrConfiguration
		}
		removed, err := removeTerminalEventRecord(base, directory, id)
		if err != nil {
			return err
		}
		changed[directory] = changed[directory] || removed
	}
	return nil
}

func syncPrivateTerminalEventDirectories(base string, changed map[string]bool) error {
	for directory, modified := range changed {
		if !modified {
			continue
		}
		if err := recordfile.SyncDirectory(filepath.Join(base, directory)); err != nil {
			return err
		}
	}
	return nil
}
