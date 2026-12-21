package models

import (
	"encoding/json"
	"fmt"
	"slices"
	"unicode"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

const maxModelFactsRows = 4096

// ModelInfo is one provider-reported model. A nil Efforts slice means that
// the provider did not report per-model effort metadata; an empty, non-nil
// slice means that it explicitly reported no effort choices.
type ModelInfo struct {
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	Efforts       []string `json:"efforts"`
	DefaultEffort string   `json:"default_effort,omitempty"`
}

// ModelCatalog is the sanitized result of one native model discovery.
// Models and Efforts contain model facts only; provider account, credential,
// header, and option data never crosses this boundary.
type ModelCatalog struct {
	Status     string      `json:"status"`
	ReasonCode string      `json:"reason_code"`
	Complete   bool        `json:"complete"`
	Source     string      `json:"source"`
	Models     []ModelInfo `json:"models"`
	Efforts    []string    `json:"efforts"`
}

// ModelExchange is the pure line protocol used when a provider's discovery
// command needs an initial request and subsequent replies. The shared core
// owns the process, pipes, deadlines, capture, and stdin close.
type ModelExchange interface {
	Start() ([][]byte, error)
	Accept(line []byte) (replies [][]byte, done bool, err error)
}

// ModelDiscoveryDefinition describes one provider-owned discovery command.
// Capability is the command-specific version/help contract checked before
// Arguments runs. Callback fields are intentionally excluded from the
// serialized inspection binding; the core invokes them inside the already-
// supervised lifetime.
type ModelDiscoveryDefinition struct {
	Arguments   []string                                                              `json:"arguments"`
	Source      string                                                                `json:"source"`
	Capability  contract.RuntimeCapability                                            `json:"capability"`
	NewExchange func() ModelExchange                                                  `json:"-"`
	Project     func(stdout, stderr, help []byte, success bool) (ModelCatalog, error) `json:"-"`
}

// ValidateModelCatalog checks the bounded, nonsecret facts that an adapter is
// allowed to publish. It deliberately validates shape and text safety only;
// model IDs are provider-owned and are not compared with an allowlist.
func ValidateModelCatalog(catalog ModelCatalog) error {
	if err := validateModelCatalogStatus(catalog); err != nil {
		return err
	}
	if len(catalog.Models) > maxModelFactsRows {
		return fmt.Errorf("model catalog has too many models")
	}
	if err := validateModelText("catalog source", catalog.Source, false); err != nil {
		return err
	}
	if err := validateModelText("catalog reason code", catalog.ReasonCode, false); err != nil {
		return err
	}
	if err := validateModelChoices("catalog efforts", catalog.Efforts); err != nil {
		return err
	}
	if err := validateModelRows(catalog.Models); err != nil {
		return err
	}
	data, err := json.Marshal(catalog)
	if err != nil {
		return fmt.Errorf("marshal model catalog: %w", err)
	}
	if len(data)+1 > contract.MaxModelFactsBytes {
		return fmt.Errorf("model catalog exceeds %d bytes", contract.MaxModelFactsBytes)
	}
	return nil
}

func validateModelRows(models []ModelInfo) error {
	seen := make(map[string]struct{}, len(models))
	for index, model := range models {
		if err := validateModelText(fmt.Sprintf("model %d id", index), model.ID, false); err != nil {
			return err
		}
		if _, exists := seen[model.ID]; exists {
			return fmt.Errorf("duplicate model id %q", model.ID)
		}
		seen[model.ID] = struct{}{}
		if err := validateModelText(fmt.Sprintf("model %d name", index), model.Name, true); err != nil {
			return err
		}
		if err := validateModelChoices(fmt.Sprintf("model %d efforts", index), model.Efforts); err != nil {
			return err
		}
		if err := validateModelText(fmt.Sprintf("model %d default effort", index), model.DefaultEffort, true); err != nil {
			return err
		}
		if model.DefaultEffort != "" && model.Efforts != nil && !slices.Contains(model.Efforts, model.DefaultEffort) {
			return fmt.Errorf("model %q default effort is not listed", model.ID)
		}
	}
	return nil
}

func validateModelCatalogStatus(catalog ModelCatalog) error {
	if catalog.Source == "" || catalog.ReasonCode == "" {
		return fmt.Errorf("model catalog source and reason code are required")
	}
	if catalog.Models == nil {
		return fmt.Errorf("model catalog models must be an array")
	}
	switch catalog.Status {
	case "available":
		if !catalog.Complete || len(catalog.Models) == 0 {
			return fmt.Errorf("available model catalog must be complete and nonempty")
		}
	case "partial":
		if catalog.Complete || len(catalog.Models) == 0 {
			return fmt.Errorf("partial model catalog must be incomplete and nonempty")
		}
	case "blocked", "unavailable", "failed":
		if catalog.Complete || len(catalog.Models) != 0 {
			return fmt.Errorf("%s model catalog must be incomplete and empty", catalog.Status)
		}
	default:
		return fmt.Errorf("unknown model catalog status %q", catalog.Status)
	}
	return nil
}

func validateModelText(label, value string, optional bool) error {
	if optional && value == "" {
		return nil
	}
	if value == "" {
		return fmt.Errorf("%s is empty", label)
	}
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s is invalid UTF-8", label)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return fmt.Errorf("%s contains a control character", label)
		}
	}
	return nil
}

func validateModelChoices(label string, choices []string) error {
	if len(choices) > maxModelFactsRows {
		return fmt.Errorf("%s has too many choices", label)
	}
	seen := make(map[string]struct{}, len(choices))
	for _, choice := range choices {
		if err := validateModelText(label, choice, false); err != nil {
			return err
		}
		if _, exists := seen[choice]; exists {
			return fmt.Errorf("%s contains duplicate choice %q", label, choice)
		}
		seen[choice] = struct{}{}
	}
	return nil
}
