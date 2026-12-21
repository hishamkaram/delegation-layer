package descriptor

import (
	"errors"
	"fmt"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/config"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

// ErrInvalidDescriptor identifies malformed immutable discovery metadata.
var ErrInvalidDescriptor = errors.New("invalid provider descriptor")

func Validate(description providercontract.Description) error {
	if err := config.ValidateProvider(description.ID); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDescriptor, err)
	}
	if err := validateRequiredOptions(description); err != nil {
		return err
	}
	if err := validateOptions(description.SupportedOptions); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDescriptor, err)
	}
	if err := validateModes(description.SupportedModes); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDescriptor, err)
	}
	if err := validateInteractionCapability(description); err != nil {
		return err
	}
	if err := validateReadOnlyCapability(description); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDescriptor, err)
	}
	if !validContinuationMode(description.Continuation) {
		return fmt.Errorf("%w: provider %s has invalid continuation mode %q", ErrInvalidDescriptor, description.ID, description.Continuation)
	}
	if description.Continuation == providercontract.ContinuationCheckpoint {
		return fmt.Errorf("%w: provider %s advertises unsupported checkpoint continuation", ErrInvalidDescriptor, description.ID)
	}
	continuationOption := slices.Contains(description.SupportedOptions, providercontract.OptionContinuation)
	if continuationOption != (description.Continuation == providercontract.ContinuationNative) {
		return fmt.Errorf("%w: provider %s has inconsistent continuation metadata", ErrInvalidDescriptor, description.ID)
	}
	if err := ValidateRuntimeCapability(description.Runtime); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDescriptor, err)
	}
	return validateDiscoverable(description)
}

func validateDiscoverable(description providercontract.Description) error {
	if !description.Discoverable {
		return nil
	}
	if len(description.SupportedModes) == 0 {
		return fmt.Errorf("%w: discoverable provider %s has no supported mode", ErrInvalidDescriptor, description.ID)
	}
	// Help arguments name an inspectable command invocation; version arguments
	// alone prove no native capability and never suffice.
	if len(description.Runtime.RequiredFlags) == 0 && len(description.Runtime.HelpArgs) == 0 {
		return fmt.Errorf("%w: discoverable provider %s has no runtime help command or flag requirements", ErrInvalidDescriptor, description.ID)
	}
	return nil
}

func validateReadOnlyCapability(description providercontract.Description) error {
	if !description.Discoverable {
		return nil
	}
	readOnlyMode := slices.Contains(description.SupportedModes, config.ModeReadOnly)
	metadata := description.ReadOnly
	if !readOnlyMode {
		if metadata.Supported || metadata.Mechanism != "" || metadata.Containment != "" {
			return fmt.Errorf("provider %s has read-only metadata without read-only mode", description.ID)
		}
		return nil
	}
	if !metadata.Supported {
		return fmt.Errorf("provider %s advertises read-only mode without read-only capability", description.ID)
	}
	if !validReadOnlyMechanism(metadata.Mechanism) {
		return fmt.Errorf("provider %s has invalid read-only mechanism %q", description.ID, metadata.Mechanism)
	}
	if metadata.Containment != providercontract.ReadOnlyProviderOwned {
		return fmt.Errorf("provider %s has invalid read-only containment %q", description.ID, metadata.Containment)
	}
	return nil
}

func validReadOnlyMechanism(mechanism providercontract.ReadOnlyMechanism) bool {
	switch mechanism {
	case providercontract.ReadOnlyNativePlan, providercontract.ReadOnlyNativeSandbox, providercontract.ReadOnlyToolAllowlist:
		return true
	default:
		return false
	}
}

func validContinuationMode(mode providercontract.ContinuationMode) bool {
	switch mode {
	case providercontract.ContinuationNative, providercontract.ContinuationCheckpoint, providercontract.ContinuationUnsupported:
		return true
	default:
		return false
	}
}
