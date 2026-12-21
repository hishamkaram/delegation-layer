package profile

import (
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/runnercheck"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ForRunner adds the final executable identity check that
// is possible only inside the queued runner process, immediately before the
// provider turn. Native ownership and immutable records retain existing
// images; a managed successor requires the selected installed role.
func (profiles Profiles) ForRunner(root string, req taskspec.TaskRecord, meta taskmeta.MetaRecord, store *taskdir.Store, currentExecutable, runnerOwnership, configuredRole string) (profile providerprofile.PreparedProfile, resultErr error) {
	candidate, facts, err := profiles.Existing(root, req, meta)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	if err = runnercheck.Validate(root, candidate, req, meta, store, currentExecutable, runnerOwnership, configuredRole); err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return finalizeMatchedProfile(candidate, facts, root, req, meta)
}
