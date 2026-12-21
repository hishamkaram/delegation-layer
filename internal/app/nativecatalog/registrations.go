package nativecatalog

import (
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity"
	antigravitymodels "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/models"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude"
	claudemodels "github.com/hishamkaram/delegation-layer/internal/provider/claude/models"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex"
	codexmodels "github.com/hishamkaram/delegation-layer/internal/provider/codex/models"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode"
	opencodemodels "github.com/hishamkaram/delegation-layer/internal/provider/opencode/models"
	"github.com/hishamkaram/delegation-layer/internal/provider/pi"
	pimodels "github.com/hishamkaram/delegation-layer/internal/provider/pi/models"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// New constructs the production registration once per command
// invocation. The fixture interpreter is historical-only: it remains
// available for collection but has no preparation function and is omitted
// from discovery.
func New() commonprovider.Catalog {
	fixture, err := predicate.Default().Resolve(predicateref.FixturePredicateRef())
	if err != nil {
		panic(err) // the immutable built-in fixture contract is a build invariant
	}
	catalog, err := commonprovider.NewCatalog(
		ccr.Registration(),
		withModels(antigravity.Registration(), antigravitymodels.ModelDiscovery),
		withModels(codex.Registration(), codexmodels.ModelDiscovery),
		codex.ReviewRegistration(),
		withModels(claude.Registration(), claudemodels.ModelDiscovery),
		withModels(pi.Registration(), pimodels.ModelDiscovery),
		withModels(opencode.Registration(), opencodemodels.ModelDiscovery),
		commonprovider.Registration{
			Description: providercontract.Description{
				ID:           config.ProviderFixture,
				Discoverable: false,
			},
			Interpreters: []predicate.Interpreter{fixture},
		},
	)
	if err != nil {
		panic(err) // compiled registrations are validated before command use
	}
	return catalog
}

func withModels(registration commonprovider.Registration, models func() providermodels.ModelDiscoveryDefinition) commonprovider.Registration {
	registration.Models = models
	return registration
}
