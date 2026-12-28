package descriptor

import (
	"fmt"
	"slices"

	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

func validateInteractionCapability(description providercontract.Description) error {
	capability := description.Interaction
	declared := slices.Contains(description.SupportedOptions, providercontract.OptionInteractive)
	if declared != (capability.Clarification || capability.Steering) {
		return fmt.Errorf("%w: inconsistent interaction options", ErrInvalidDescriptor)
	}
	if description.DefaultInteractive && !declared {
		return fmt.Errorf("%w: interactive default without interaction support", ErrInvalidDescriptor)
	}
	if declared && len(capability.SupportedModes) == 0 {
		return fmt.Errorf("%w: missing interaction permission modes", ErrInvalidDescriptor)
	}
	for _, mode := range capability.SupportedModes {
		if !declared || !slices.Contains(description.SupportedModes, mode) {
			return fmt.Errorf("%w: invalid interaction permission mode", ErrInvalidDescriptor)
		}
	}
	return nil
}
