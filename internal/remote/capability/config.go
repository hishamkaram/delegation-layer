// Package capability decides which task options the selected destination supports.
package capability

import (
	"errors"
	"fmt"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task/connectorfeature"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
)

const OutputSilenceCapability = "output-silence-timeout-v1"

// InteractionVersionCapability names support for the interaction fields added
// in journal version 2.
const InteractionVersionCapability = "interaction-version-2"

// UnansweredReplyCapability names support for a reply without answers: a
// declined or cancelled request, or one whose optional questions are all
// skipped. It came with journal version 3.
const UnansweredReplyCapability = "interaction-version-3"

var ErrCapabilityUnsupported = errors.New("remote capability unsupported")

// PrepareExecutionBudgetConfig prevents an unlimited intent from being frozen
// for a destination that has not advertised the matching execution semantics.
func PrepareExecutionBudgetConfig(config taskrequest.TaskConfig, capabilities []string) error {
	if config.Budget == "unlimited" && !slices.Contains(capabilities, connectorfeature.ExecutionBudgetFeature) {
		return fmt.Errorf("%w: %s", ErrCapabilityUnsupported, connectorfeature.ExecutionBudgetFeature)
	}
	return nil
}

// NormalizeOutputSilenceConfig resolves effective off before an intent freezes.
// It never edits an existing intent or changes a positive duration's value.
func NormalizeOutputSilenceConfig(config taskrequest.TaskConfig) (taskrequest.TaskConfig, error) {
	duration, err := silencepolicy.ParseOutputSilenceTimeout(config.OutputSilenceTimeout)
	if err != nil {
		return config, err
	}
	config.OutputSilenceTimeout = ""
	if duration > 0 {
		config.OutputSilenceTimeout = duration.String()
	}
	return config, nil
}

// PrepareOutputSilenceConfig checks a previously observed capability list.
// Coordinator admission independently rechecks support before its first send.
func PrepareOutputSilenceConfig(config taskrequest.TaskConfig, capabilities []string) (taskrequest.TaskConfig, error) {
	normalized, err := NormalizeOutputSilenceConfig(config)
	if err != nil {
		return config, err
	}
	if normalized.OutputSilenceTimeout != "" && !slices.Contains(capabilities, OutputSilenceCapability) {
		return config, ErrCapabilityUnsupported
	}
	return normalized, nil
}
