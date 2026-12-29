package preflightcase

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// DefaultInteractiveCatalog offers providers whose new tasks are interactive
// unless the caller says otherwise. They write as well as read, but can only be
// interactive while reading.
func DefaultInteractiveCatalog(t *testing.T, prepare providercandidate.PrepareCandidate, ids ...string) commonprovider.Catalog {
	t.Helper()
	base := Catalog(t, prepare).Descriptions()[0]
	base.DefaultInteractive = true
	base.SupportedModes = []string{config.ModeReadOnly, config.ModeWorkspaceWrite}
	base.SupportedOptions = append(base.SupportedOptions, providercontract.OptionInteractive)
	base.Interaction = taskinteraction.InteractionCapabilities{Clarification: true, SupportedModes: []string{config.ModeReadOnly}}
	registrations := make([]commonprovider.Registration, 0, len(ids))
	for _, id := range ids {
		description := base
		description.ID = id
		writing := Predicate(id)
		writing.Mode = config.ModeWorkspaceWrite
		registrations = append(registrations, commonprovider.Registration{
			Description: description, Prepare: prepare, Interpreters: []predicate.Interpreter{Reject(Predicate(id)), Reject(writing)},
		})
	}
	catalog, err := commonprovider.NewCatalog(registrations...)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}
