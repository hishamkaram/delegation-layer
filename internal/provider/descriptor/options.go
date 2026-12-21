package descriptor

import (
	"fmt"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/config"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

func validateRequiredOptions(description providercontract.Description) error {
	if err := validateOptions(description.RequiredOptions); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDescriptor, err)
	}
	for _, option := range description.RequiredOptions {
		if !slices.Contains(description.SupportedOptions, option) {
			return fmt.Errorf("%w: required option %s is not supported", ErrInvalidDescriptor, option)
		}
	}
	return nil
}

func validateOptions(options []string) error {
	seenOptions := make(map[string]struct{}, len(options))
	for _, option := range options {
		if !validOption(option) {
			return fmt.Errorf("unsupported request option %q", option)
		}
		if _, exists := seenOptions[option]; exists {
			return fmt.Errorf("duplicate request option %q", option)
		}
		seenOptions[option] = struct{}{}
	}
	return nil
}

func validateModes(modes []string) error {
	seen := make(map[string]struct{}, len(modes))
	for _, mode := range modes {
		if err := config.ValidateMode(mode); err != nil {
			return err
		}
		if _, exists := seen[mode]; exists {
			return fmt.Errorf("duplicate supported mode %q", mode)
		}
		seen[mode] = struct{}{}
	}
	return nil
}

func ValidateRuntimeCapability(capability providercontract.RuntimeCapability) error {
	seenVersionArgs := make(map[string]struct{}, len(capability.VersionArgs))
	for _, arg := range capability.VersionArgs {
		if arg == "" || strings.ContainsAny(arg, "\x00 \t\r\n") {
			return fmt.Errorf("invalid runtime version argument %q", arg)
		}
		if _, exists := seenVersionArgs[arg]; exists {
			return fmt.Errorf("duplicate runtime version argument %q", arg)
		}
		seenVersionArgs[arg] = struct{}{}
	}
	seenHelpArgs := make(map[string]struct{}, len(capability.HelpArgs))
	for _, arg := range capability.HelpArgs {
		if arg == "" || strings.ContainsAny(arg, "\x00 \t\r\n") {
			return fmt.Errorf("invalid runtime help argument %q", arg)
		}
		if _, exists := seenHelpArgs[arg]; exists {
			return fmt.Errorf("duplicate runtime help argument %q", arg)
		}
		seenHelpArgs[arg] = struct{}{}
	}
	seenFlags := make(map[string]struct{}, len(capability.RequiredFlags))
	for _, flag := range capability.RequiredFlags {
		if flag == "" || !strings.HasPrefix(flag, "-") || strings.ContainsAny(flag, "\x00 \t\r\n") {
			return fmt.Errorf("invalid required runtime flag %q", flag)
		}
		if _, exists := seenFlags[flag]; exists {
			return fmt.Errorf("duplicate required runtime flag %q", flag)
		}
		seenFlags[flag] = struct{}{}
	}
	return nil
}

func validOption(option string) bool {
	switch option {
	case providercontract.OptionContinuation, providercontract.OptionEffort, providercontract.OptionModel, providercontract.OptionNativeTimeout, providercontract.OptionInteractive, providercontract.OptionReviewTarget:
		return true
	default:
		return false
	}
}
