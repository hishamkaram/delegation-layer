package permission

import (
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/config"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Validate rejects incompatible capabilities before preparing the native candidate.
func Validate(request taskspec.TaskRecord, description providercontract.Description) error {
	if request.Mode == "" || request.RequestedConfig.Permission == "" || request.Mode != request.RequestedConfig.Permission {
		return taskfault.ErrIdentityMismatch
	}
	if err := config.ValidateMode(request.Mode); err != nil {
		return err
	}
	if !slices.Contains(description.SupportedModes, request.Mode) {
		return unsupportedPermission(request.Provider, request.Mode, description.SupportedModes)
	}
	if !utf8.ValidString(request.CanonicalCwd) && (!description.ByteCwd || request.RequestedConfig.Interactive) {
		return fmt.Errorf("%w: selected provider protocol requires UTF-8 cwd", ErrUnsupportedCwdEncoding)
	}
	if request.RequestedConfig.Interactive && !slices.Contains(description.Interaction.SupportedModes, request.Mode) {
		return fmt.Errorf("%w: interaction unavailable for permission mode %s", ErrUnsupportedOption, request.Mode)
	}
	return validateRequestOptions(request, description)
}

// ValidateBrief rejects a brief that an interactive protocol cannot send as
// text. An ordinary task passes the same bytes to its provider unchanged.
func ValidateBrief(brief []byte, interactive bool) error {
	if interactive && !utf8.Valid(brief) {
		return fmt.Errorf("%w: interactive tasks require a UTF-8 brief", ErrUnsupportedBriefEncoding)
	}
	return nil
}

func validateRequestOptions(request taskspec.TaskRecord, description providercontract.Description) error {
	options := []struct {
		name    string
		present bool
	}{
		{name: providercontract.OptionContinuation, present: request.PriorSession != nil},
		{name: providercontract.OptionInteractive, present: request.RequestedConfig.Interactive},
		// The explicit default is a provider-default selection, so it does not
		// request an effort override and must retain compatibility with agy's
		// existing persisted request representation.
		{name: providercontract.OptionEffort, present: request.RequestedConfig.Effort != "" && request.RequestedConfig.Effort != "default"},
		{name: providercontract.OptionModel, present: request.RequestedConfig.Model != ""},
		{name: providercontract.OptionNativeTimeout, present: request.RequestedConfig.NativeTimeout != ""},
		{name: providercontract.OptionReviewTarget, present: request.RequestedConfig.ReviewTarget != nil},
	}
	for _, option := range options {
		if !option.present && slices.Contains(description.RequiredOptions, option.name) {
			return fmt.Errorf("%w: %s requires --%s", ErrUnsupportedOption, request.Provider, option.name)
		}
		if option.present && !slices.Contains(description.SupportedOptions, option.name) {
			return fmt.Errorf("%w: %s does not support %s", ErrUnsupportedOption, request.Provider, option.name)
		}
	}
	return nil
}
