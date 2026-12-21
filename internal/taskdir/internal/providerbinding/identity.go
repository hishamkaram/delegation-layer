package providerbinding

import (
	"github.com/hishamkaram/delegation-layer/internal/task/providerref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

func MatchesRequest(req *taskspec.TaskRecord, provider, conversation string) bool {
	return provider == req.Provider && (req.PriorSession == nil || conversation == req.PriorSession.ConversationID)
}

func Same(old, candidate *providerref.ProviderRefRecord) bool {
	return old.Provider == candidate.Provider && old.ConversationID == candidate.ConversationID
}

func Validate(r *providerref.ProviderRefRecord, req *taskspec.TaskRecord, root, id, spec, meta string) error {
	if err := providerref.ValidateProviderRefRecord(r); err != nil {
		return recordfault.Content(err)
	}
	if r.RootID != root || r.TaskID != id || r.SpecSHA256 != spec || r.MetaSHA256 != meta || !MatchesRequest(req, r.Provider, r.ConversationID) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
