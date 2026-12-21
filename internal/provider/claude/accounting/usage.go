package accounting

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

const maxModelRecords = 128

type Usage struct {
	usage         *usageEnvelope
	modelUsage    []modelUsageRecord
	totalCostUSD  *string
	durationMS    *int64
	numTurns      *int64
	usagePresent  bool
	usageReliable bool
}

func ParseLegacy(fields map[string]json.RawMessage) (Usage, error) {
	usage, err := parseUsageEnvelope(fields)
	if err != nil {
		return Usage{}, err
	}
	modelUsage, err := parseModelUsage(fields)
	if err != nil {
		return Usage{}, err
	}
	totalCostUSD, err := optionalDecimalField(fields, "total_cost_usd")
	if err != nil {
		return Usage{}, err
	}
	durationMS, err := optionalNonnegativeIntField(fields, "duration_ms")
	if err != nil {
		return Usage{}, err
	}
	numTurns, err := optionalNonnegativeIntField(fields, "num_turns")
	if err != nil {
		return Usage{}, err
	}
	return Usage{usage: usage, modelUsage: modelUsage, totalCostUSD: totalCostUSD, durationMS: durationMS, numTurns: numTurns}, nil
}

// usageEnvelope mirrors provider-reported main-loop counters. Every pointer
// remains nil when Claude omits a counter or reports JSON null; no total is
// calculated from the other counters.
type usageEnvelope struct {
	input         *int64
	output        *int64
	thinking      *int64
	total         *int64
	cacheRead     *int64
	cacheCreation *int64
}

type modelUsageRecord struct {
	model         string
	input         *int64
	output        *int64
	thinking      *int64
	total         *int64
	cacheRead     *int64
	cacheCreation *int64
	costUSD       *string
}

func parseUsageEnvelope(fields map[string]json.RawMessage) (*usageEnvelope, error) {
	raw, ok := fields["usage"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var usageFields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &usageFields); err != nil || usageFields == nil {
		return nil, errors.New("result usage is not an object")
	}
	usage := &usageEnvelope{}
	var err error
	if usage.input, err = optionalNonnegativeIntField(usageFields, "input_tokens"); err != nil {
		return nil, err
	}
	if usage.output, err = optionalNonnegativeIntField(usageFields, "output_tokens"); err != nil {
		return nil, err
	}
	if usage.thinking, err = optionalNonnegativeIntField(usageFields, "thinking_tokens"); err != nil {
		return nil, err
	}
	if usage.total, err = optionalNonnegativeIntField(usageFields, "total_tokens"); err != nil {
		return nil, err
	}
	if usage.cacheRead, err = optionalNonnegativeIntField(usageFields, "cache_read_input_tokens"); err != nil {
		return nil, err
	}
	if usage.cacheCreation, err = optionalNonnegativeIntField(usageFields, "cache_creation_input_tokens"); err != nil {
		return nil, err
	}
	return usage, nil
}

func parseModelUsage(fields map[string]json.RawMessage) ([]modelUsageRecord, error) {
	raw, ok := fields["modelUsage"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var models map[string]json.RawMessage
	if err := json.Unmarshal(raw, &models); err != nil || models == nil {
		return nil, errors.New("result modelUsage is not an object")
	}
	if len(models) > maxModelRecords {
		return nil, fmt.Errorf("result modelUsage exceeds bounded record count %d", maxModelRecords)
	}
	keys := make([]string, 0, len(models))
	for model := range models {
		if !streamfield.ValidModelName(model) || len(model) > streamfield.MaxModelNameBytes {
			return nil, errors.New("result modelUsage contains an invalid model name")
		}
		keys = append(keys, model)
	}
	// Sorting makes interpretation deterministic even though JSON object map
	// iteration has deliberately unspecified order.
	slices.Sort(keys)
	result := make([]modelUsageRecord, 0, len(keys))
	for _, model := range keys {
		var modelFields map[string]json.RawMessage
		if err := json.Unmarshal(models[model], &modelFields); err != nil || modelFields == nil {
			return nil, fmt.Errorf("result modelUsage[%q] is not an object", model)
		}
		record, err := parseModelUsageRecord(model, modelFields)
		if err != nil {
			return nil, err
		}
		result = append(result, record)
	}
	return result, nil
}

func parseModelUsageRecord(model string, fields map[string]json.RawMessage) (modelUsageRecord, error) {
	record := modelUsageRecord{model: model}
	var err error
	if record.input, err = optionalNonnegativeIntField(fields, "inputTokens"); err != nil {
		return modelUsageRecord{}, fmt.Errorf("modelUsage[%q] inputTokens: %w", model, err)
	}
	if record.output, err = optionalNonnegativeIntField(fields, "outputTokens"); err != nil {
		return modelUsageRecord{}, fmt.Errorf("modelUsage[%q] outputTokens: %w", model, err)
	}
	if record.thinking, err = optionalNonnegativeIntField(fields, "thinkingTokens"); err != nil {
		return modelUsageRecord{}, fmt.Errorf("modelUsage[%q] thinkingTokens: %w", model, err)
	}
	if record.total, err = optionalNonnegativeIntField(fields, "totalTokens"); err != nil {
		return modelUsageRecord{}, fmt.Errorf("modelUsage[%q] totalTokens: %w", model, err)
	}
	if record.cacheRead, err = optionalNonnegativeIntField(fields, "cacheReadInputTokens"); err != nil {
		return modelUsageRecord{}, fmt.Errorf("modelUsage[%q] cacheReadInputTokens: %w", model, err)
	}
	if record.cacheCreation, err = optionalNonnegativeIntField(fields, "cacheCreationInputTokens"); err != nil {
		return modelUsageRecord{}, fmt.Errorf("modelUsage[%q] cacheCreationInputTokens: %w", model, err)
	}
	if record.costUSD, err = optionalDecimalField(fields, "costUSD"); err != nil {
		return modelUsageRecord{}, fmt.Errorf("modelUsage[%q] costUSD: %w", model, err)
	}
	return record, nil
}

func optionalNonnegativeIntField(fields map[string]json.RawMessage, name string) (*int64, error) {
	raw, ok := fields[name]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var value int64
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("%s is not an integer", name)
	}
	if value < 0 {
		return nil, fmt.Errorf("%s is negative", name)
	}
	return &value, nil
}

func optionalDecimalField(fields map[string]json.RawMessage, name string) (*string, error) {
	raw, ok := fields[name]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
		return nil, fmt.Errorf("%s is not a JSON number", name)
	}
	value := string(trimmed)
	if err := validateDecimal(value); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &value, nil
}

func validateDecimal(value string) error {
	var parsed float64
	if err := json.Unmarshal([]byte(value), &parsed); err != nil || parsed < 0 {
		return errors.New("must be a finite nonnegative number")
	}
	if err := taskusage.ValidateUsageMetadata(&taskusage.UsageMetadata{
		Scope: taskusage.UsageScopeWholeTree, Source: taskusage.UsageSourceProviderEnvelope,
		Reliability: taskusage.UsageReliabilityReported, EstimatedCostUSD: &value,
	}); err != nil {
		return err
	}
	return nil
}

// Records preserves independent native accounting views. Aggregate
// total_cost_usd and per-model modelUsage records intentionally remain separate
// records; callers must not add overlapping whole-tree records together.
func (result Usage) Records(initModel string, current bool, reliability string) []taskusage.UsageMetadata {
	if current && !result.usageReliable {
		reliability = taskusage.UsageReliabilityUnreliable
	}
	usage := make([]taskusage.UsageMetadata, 0, 2+len(result.modelUsage))
	if result.usage != nil || result.numTurns != nil || result.durationMS != nil {
		main := taskusage.UsageMetadata{
			Scope: taskusage.UsageScopeMainAgent, Source: taskusage.UsageSourceProviderEnvelope,
			Reliability: reliability, NumTurns: result.numTurns,
			DurationSeconds: durationSeconds(result.durationMS),
		}
		if result.usage != nil {
			main.InputTokens = result.usage.input
			main.OutputTokens = result.usage.output
			main.ThinkingTokens = result.usage.thinking
			main.TotalTokens = result.usage.total
			main.CacheReadTokens = result.usage.cacheRead
			main.CacheCreationTokens = result.usage.cacheCreation
		}
		if initModel != "" {
			model := initModel
			main.Model = &model
		}
		usage = append(usage, main)
	}
	if result.totalCostUSD != nil {
		cost := *result.totalCostUSD
		usage = append(usage, taskusage.UsageMetadata{
			Scope: taskusage.UsageScopeWholeTree, Source: taskusage.UsageSourceProviderEnvelope,
			Reliability: reliability, EstimatedCostUSD: &cost,
		})
	}
	for _, modelRecord := range result.modelUsage {
		model := modelRecord.model
		usage = append(usage, taskusage.UsageMetadata{
			Scope: taskusage.UsageScopeWholeTree, Source: taskusage.UsageSourceProviderEnvelope,
			Reliability: reliability, Model: &model,
			InputTokens: modelRecord.input, OutputTokens: modelRecord.output,
			ThinkingTokens: modelRecord.thinking, TotalTokens: modelRecord.total,
			CacheReadTokens: modelRecord.cacheRead, CacheCreationTokens: modelRecord.cacheCreation,
			EstimatedCostUSD: modelRecord.costUSD,
		})
	}
	return usage
}

func durationSeconds(milliseconds *int64) *string {
	if milliseconds == nil {
		return nil
	}
	seconds := strconv.FormatInt(*milliseconds/1000, 10)
	remainder := *milliseconds % 1000
	if remainder == 0 {
		return &seconds
	}
	value := fmt.Sprintf("%s.%03d", seconds, remainder)
	value = strings.TrimRight(value, "0")
	return &value
}

func claudeCurrentOptionalDecimal(fields map[string]providerjson.Value, name string) (*string, error) {
	value, ok := fields[name]
	if !ok || providerjson.IsBoundedNull(value) {
		return nil, nil
	}
	raw, err := value.Raw(128)
	if err != nil {
		return nil, err
	}
	text := string(bytes.TrimSpace(raw))
	if err := validateDecimal(text); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &text, nil
}

func ParseCurrent(value providerjson.Value) Usage {
	usageFields, usageProblem := selectClaudeCurrentUsageFields(value)
	metadata := parseClaudeCurrentUsage(usageFields)
	if usageProblem {
		metadata.usagePresent = true
		metadata.usageReliable = false
	}
	return metadata
}

func selectClaudeCurrentUsageFields(value providerjson.Value) (map[string]providerjson.Value, bool) {
	names := []string{"usage", "modelUsage", "total_cost_usd", "duration_ms", "num_turns"}
	fields, err := value.Object(names...)
	if err == nil {
		return fields, false
	}
	// Optional accounting is advisory. Isolate each member so a duplicate
	// optional field does not hide valid siblings or reject the answer.
	fields = make(map[string]providerjson.Value, len(names))
	problem := false
	for _, name := range names {
		selected, selectedErr := value.Object(name)
		if selectedErr != nil {
			problem = true
			continue
		}
		if field, present := selected[name]; present {
			fields[name] = field
		}
	}
	return fields, problem
}

// parseClaudeCurrentUsage treats provider accounting as advisory. A malformed
// optional usage object must not turn an otherwise valid answer into a native
// failure, and unknown provider counters are intentionally not synthesized.
func parseClaudeCurrentUsage(fields map[string]providerjson.Value) Usage {
	metadata := Usage{usageReliable: true}
	if usageValue, present := fields["usage"]; present {
		metadata.usagePresent = true
		metadata.usage, metadata.usageReliable = parseClaudeCurrentTokenUsage(usageValue)
	}
	if value, present := fields["modelUsage"]; present {
		// The current parser deliberately does not retain arbitrary model-keyed
		// envelopes. Validate their JSON shape, but do not flatten or invent
		// per-model totals. A malformed optional envelope is warned about below.
		metadata.usagePresent = true
		if err := value.Validate(); err != nil {
			metadata.usageReliable = false
		}
	}
	for _, name := range []string{"total_cost_usd", "duration_ms", "num_turns"} {
		applyClaudeCurrentScalarUsage(&metadata, fields, name)
	}
	return metadata
}

func parseClaudeCurrentTokenUsage(value providerjson.Value) (*usageEnvelope, bool) {
	usage := &usageEnvelope{}
	if providerjson.IsBoundedNull(value) {
		return usage, false
	}
	fields, err := value.Object("input_tokens", "output_tokens", "thinking_tokens", "total_tokens", "cache_read_input_tokens", "cache_creation_input_tokens")
	if err != nil {
		return usage, false
	}
	reliable := true
	known := 0
	usage.input, reliable = claudeCurrentUsageCounter(fields, "input_tokens", reliable, &known)
	usage.output, reliable = claudeCurrentUsageCounter(fields, "output_tokens", reliable, &known)
	usage.thinking, reliable = claudeCurrentUsageCounter(fields, "thinking_tokens", reliable, &known)
	usage.total, reliable = claudeCurrentUsageCounter(fields, "total_tokens", reliable, &known)
	usage.cacheRead, reliable = claudeCurrentUsageCounter(fields, "cache_read_input_tokens", reliable, &known)
	usage.cacheCreation, reliable = claudeCurrentUsageCounter(fields, "cache_creation_input_tokens", reliable, &known)
	return usage, reliable && known > 0
}

func applyClaudeCurrentScalarUsage(metadata *Usage, fields map[string]providerjson.Value, name string) {
	value, present := fields[name]
	if !present {
		return
	}
	metadata.usagePresent = true
	if providerjson.IsBoundedNull(value) {
		metadata.usageReliable = false
		return
	}
	switch name {
	case "total_cost_usd":
		decoded, err := claudeCurrentOptionalDecimal(fields, name)
		if err != nil {
			metadata.usageReliable = false
			return
		}
		metadata.totalCostUSD = decoded
	case "duration_ms":
		decoded, err := streamfield.OptionalNonnegativeInt(fields, name)
		if err != nil {
			metadata.usageReliable = false
			return
		}
		metadata.durationMS = decoded
	case "num_turns":
		decoded, err := streamfield.OptionalNonnegativeInt(fields, name)
		if err != nil {
			metadata.usageReliable = false
			return
		}
		metadata.numTurns = decoded
	}
}

func claudeCurrentUsageCounter(fields map[string]providerjson.Value, name string, reliable bool, known *int) (*int64, bool) {
	value, present := fields[name]
	if !present {
		return nil, reliable
	}
	*known++
	if providerjson.IsBoundedNull(value) {
		return nil, false
	}
	decoded, err := streamfield.OptionalNonnegativeInt(fields, name)
	if err != nil {
		return nil, false
	}
	return decoded, reliable
}

func (result Usage) Warning(current bool) []outputdiagnostic.OutputDiagnostic {
	if !current || !result.usagePresent || result.usageReliable {
		return nil
	}
	return []outputdiagnostic.OutputDiagnostic{{
		Code:    "optional_usage_unavailable",
		Message: "Optional Claude usage could not be interpreted; the answer was assessed independently.",
		Field:   "usage",
	}}
}

// Settlement retains the follow-up's cumulative cost and reliability.
// Main-agent counters stay with the principal result.
type Settlement struct {
	costUSD           *string
	present, reliable bool
}

func (result Usage) Settlement() Settlement {
	return Settlement{costUSD: result.totalCostUSD, present: result.usagePresent, reliable: result.usageReliable}
}

func (result Usage) WithSettlement(final Settlement) Usage {
	result.totalCostUSD = final.costUSD
	result.usagePresent = result.usagePresent || final.present
	result.usageReliable = result.usageReliable && final.reliable
	return result
}
