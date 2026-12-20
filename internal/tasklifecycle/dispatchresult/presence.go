package dispatchresult

import (
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
)

func DispatchRecordLookup(requestedTaskID string, exists bool, lookupErr error) TaskRecordPresence {
	if exists {
		return RecordCreated
	}
	if lookupErr != nil || requestedTaskID != "" {
		return RecordUnknown
	}
	return RecordAbsent
}

func (result DispatchResult) RecordPresence() TaskRecordPresence {
	created := result.Creation
	if result.Existing != nil && result.Existing.Creation != nil {
		created = result.Existing.Creation
	}
	if created != nil {
		switch created.TaskRecord {
		case taskcreation.CreationRecordUnobserved:
		case taskcreation.CreationRecordUnknown:
			return RecordUnknown
		case taskcreation.CreationRecordCreated:
			return RecordCreated
		case taskcreation.CreationRecordNotCreated:
			return RecordAbsent
		}
	}
	return result.Record
}
