package profilechoice

import (
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Existing selects the recorded contract only for an admitted task. A
// continuation with its own metadata is already admitted, including interactive turns.
func Existing(request taskspec.TaskRecord, meta *metarecord.MetaRecord, catalog commonprovider.Catalog, catalogDefault, injectedProfile bool) bool {
	if meta == nil {
		return false
	}
	if catalogDefault {
		return true
	}
	if injectedProfile {
		return false
	}
	registration, err := catalog.Lookup(request.Provider)
	return err == nil && registration.PrepareExisting != nil
}
