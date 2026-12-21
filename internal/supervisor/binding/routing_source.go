package binding

import (
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// NewSavedBindingSource describes the caller's canonical record slot. It grants
// no authority: resident preparation re-reads and validates that exact record.
func NewSavedBindingSource(rootID string, kind infrabinding.SavedBindingKind, ownerID, recordID string, binding supervisorref.SupervisorRef) (infrabinding.SavedBindingSource, error) {
	digest, err := infrabinding.SavedBindingDigest(binding)
	if err != nil {
		return infrabinding.SavedBindingSource{}, err
	}
	source := infrabinding.SavedBindingSource{RootID: rootID, Kind: kind, OwnerID: ownerID, RecordID: recordID, BindingSHA256: digest}
	if err = source.Validate(); err != nil {
		return infrabinding.SavedBindingSource{}, err
	}
	return source, nil
}
