package teamdefaults

import (
	"fmt"
	"slices"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

// Registration checks only supplied capabilities. Required per-task options
// may be filled by the caller, and model discovery is deliberately advisory.
func Validate(catalog commonprovider.Catalog, defaults contract.ExecutionDefaults) error {
	registration, err := catalog.Lookup(defaults.Provider)
	if err != nil {
		return fmt.Errorf("%w: unsupported Member provider: %w", contract.ErrInvalidDefinition, err)
	}
	if !registration.Description.Discoverable {
		return fmt.Errorf("%w: Member provider has no supported execution profile", contract.ErrInvalidDefinition)
	}
	options := registration.Description.SupportedOptions
	if defaults.Model != "" && !slices.Contains(options, providercontract.OptionModel) {
		return fmt.Errorf("%w: provider does not support model overrides", contract.ErrInvalidDefinition)
	}
	if defaults.Effort != "" && defaults.Effort != "default" && !slices.Contains(options, providercontract.OptionEffort) {
		return fmt.Errorf("%w: provider does not support effort overrides", contract.ErrInvalidDefinition)
	}
	return nil
}
