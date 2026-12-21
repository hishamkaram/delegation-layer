package taskdir

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/providerref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/providerbinding"
)

// ReadProviderIdentity validates the optional side record without requiring a
// current workspace or external supervisor. Terminal readback does not call it.
func (td *TaskDir) ReadProviderIdentity() (*providerref.ProviderRefRecord, error) {
	identity, _, err := td.ReadProviderIdentityPresence()
	return identity, err
}

// ReadProviderIdentityPresence applies ReadProviderIdentity's validation and
// also reports absent=true only when the prepared set is valid and
// provider.ref.json itself does not exist. A malformed, unreadable, replaced,
// or mismatched record, or a missing prepared dependency, is never absent.
func (td *TaskDir) ReadProviderIdentityPresence() (identity *providerref.ProviderRefRecord, absent bool, err error) {
	req, _, spec, meta, err := td.loadAndValidatePreparedSet()
	if err != nil {
		return nil, false, err
	}
	path := filepath.Join(td.Dir, "provider.ref.json")
	var r providerref.ProviderRefRecord
	if err = td.store.readRecord(path, &r); err != nil {
		if !task.RecordAbsent(err) {
			return nil, false, err
		}
		// The not-exist error may come from anywhere in the read chain. Only an
		// exact entry check in the task directory classifies the record absent.
		present, statErr := td.store.entryExists(path)
		if statErr != nil {
			return nil, false, errors.Join(err, statErr)
		}
		return nil, !present, err
	}
	if err = providerbinding.Validate(&r, req, td.store.RootID, td.TaskID, spec, meta); err != nil {
		return nil, false, err
	}
	return &r, false, nil
}

// RecordProviderIdentity may run while raw streams remain open. It requires the
// same consumed runner owner and grants neither launch nor terminal authority.
func (td *TaskDir) RecordProviderIdentity(identity tasksession.SessionIdentity) error {
	state, err := td.ownedRunner()
	if err != nil {
		return err
	}
	defer state.mu.Unlock()
	if state.sealed {
		return task.ErrEvidenceFault
	}
	if err = tasksession.ValidateSessionIdentity(identity); err != nil {
		return err
	}
	req, _, spec, meta, err := td.loadAndValidatePreparedSet()
	if err != nil {
		return err
	}
	if !providerbinding.MatchesRequest(req, identity.Provider, identity.ConversationID) {
		// The mismatch is decided from the prepared request, so it is
		// released only once those prepared records are proven.
		if ackErr := td.store.acknowledgeDirectory(td.Dir); ackErr != nil {
			return ackErr
		}
		return taskfault.ErrIdentityMismatch
	}
	r := providerref.ProviderRefRecord{SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID, SpecSHA256: spec, MetaSHA256: meta, Provider: identity.Provider, ConversationID: identity.ConversationID, ObservedAt: persisttime.Timestamp()}
	if err = providerref.ValidateProviderRefRecord(&r); err != nil {
		return err
	}
	return td.recordSame("provider.ref.json", r, func() (bool, error) {
		old, e := td.ReadProviderIdentity()
		return e == nil && providerbinding.Same(old, &r), e
	})
}
