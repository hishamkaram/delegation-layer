package arguments

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/nativemode"
	printidentity "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/identity"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// validateRequest checks what both launches need.
func validateRequest(request taskspec.TaskRecord) error {
	validators := []func(taskspec.TaskRecord) error{
		validateIdentity,
		validateOptions,
		validateBounds,
		validateWorkspace,
	}
	for _, validate := range validators {
		if err := validate(request); err != nil {
			return err
		}
	}
	return nil
}

func validateIdentity(request taskspec.TaskRecord) error {
	if request.Provider != agycontract.Provider || !validMode(request.Mode) || request.RequestedConfig.Permission != request.Mode {
		return fmt.Errorf("%w: antigravity requires an explicit supported permission mode", agycontract.ErrUnsupportedProfile)
	}
	return nil
}

func validateOptions(request taskspec.TaskRecord) error {
	if model := request.RequestedConfig.Model; model != "" && !validNativeOptionText(model) {
		return fmt.Errorf("%w: model contains invalid bounded text", agycontract.ErrUnsupportedProfile)
	}
	if effort := request.RequestedConfig.Effort; nativemode.ExplicitEffort(effort) && !validNativeOptionText(effort) {
		return fmt.Errorf("%w: effort contains invalid bounded text", agycontract.ErrUnsupportedProfile)
	}
	return nil
}

func validateBounds(request taskspec.TaskRecord) error {
	if _, err := request.ExecutionBudget(); err != nil {
		return fmt.Errorf("%w: a valid finite or unlimited task budget is required: %w", agycontract.ErrUnsupportedProfile, err)
	}
	return nil
}

func validateWorkspace(request taskspec.TaskRecord) error {
	if !filepath.IsAbs(request.CanonicalCwd) || filepath.Clean(request.CanonicalCwd) != request.CanonicalCwd {
		return fmt.Errorf("%w: workspace must be an absolute canonical path", agycontract.ErrUnsupportedProfile)
	}
	return nil
}

// conversation returns the exact conversation to continue, or nothing.
func conversation(request taskspec.TaskRecord) (string, error) {
	if request.PriorSession == nil {
		return "", nil
	}
	if request.PriorSession.Provider != agycontract.Provider || !printidentity.ValidConversationID(request.PriorSession.ConversationID) {
		return "", fmt.Errorf("%w: invalid exact continuation identity", agycontract.ErrUnsupportedProfile)
	}
	return request.PriorSession.ConversationID, nil
}

func validMode(mode string) bool {
	return mode == agycontract.ModeReadOnly || mode == agycontract.ModeWorkspaceWrite
}

func validNativeOptionText(value string) bool {
	if value == "" || len(value) > controlrecord.MaxControlRecordSize || strings.TrimSpace(value) != value || !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if character < 0x20 || character == 0x7f || character >= 0x80 && character <= 0x9f {
			return false
		}
	}
	return true
}
