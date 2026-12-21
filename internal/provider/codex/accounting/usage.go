package accounting

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

// Totals mirrors the five counters copied by the observed Codex event
// processor from ThreadTokenUsage.total. Pointers preserve a missing counter;
// no task delta or synthetic total is calculated.
type Totals struct {
	present     bool
	unreliable  bool
	input       *int64
	cachedInput *int64
	cacheWrite  *int64
	output      *int64
	reasoning   *int64
}

func ParseLegacy(fields map[string]json.RawMessage) (*Totals, error) {
	rawUsage, ok := fields["usage"]
	if !ok {
		return nil, nil
	}
	var usageFields map[string]json.RawMessage
	if err := json.Unmarshal(rawUsage, &usageFields); err != nil || usageFields == nil {
		return nil, errors.New("turn.completed usage is not an object")
	}
	usage := &Totals{present: true}
	var err error
	if usage.input, err = optionalNonnegativeInt(usageFields, "input_tokens"); err != nil {
		return nil, err
	}
	if usage.cachedInput, err = optionalNonnegativeInt(usageFields, "cached_input_tokens"); err != nil {
		return nil, err
	}
	if usage.cacheWrite, err = optionalNonnegativeInt(usageFields, "cache_write_input_tokens"); err != nil {
		return nil, err
	}
	if usage.output, err = optionalNonnegativeInt(usageFields, "output_tokens"); err != nil {
		return nil, err
	}
	if usage.reasoning, err = optionalNonnegativeInt(usageFields, "reasoning_output_tokens"); err != nil {
		return nil, err
	}
	return usage, nil
}

func optionalNonnegativeInt(fields map[string]json.RawMessage, name string) (*int64, error) {
	raw, ok := fields[name]
	if !ok || string(raw) == "null" {
		return nil, nil
	}
	var value int64
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("usage %s is not an integer", name)
	}
	if value < 0 {
		return nil, fmt.Errorf("usage %s is negative", name)
	}
	return &value, nil
}

// Records converts the provider's cumulative thread totals into
// the shared nullable usage record. Reliability is selected by the predicate
// after the event stream has been classified.
func (usage *Totals) Records(reliability string) []taskusage.UsageMetadata {
	if usage == nil || !usage.present {
		return nil
	}
	if usage.unreliable {
		reliability = taskusage.UsageReliabilityUnreliable
	}
	return []taskusage.UsageMetadata{{
		Scope:               taskusage.UsageScopeConversationCumulative,
		Source:              taskusage.UsageSourceProviderEvent,
		Reliability:         reliability,
		InputTokens:         usage.input,
		OutputTokens:        usage.output,
		ThinkingTokens:      usage.reasoning,
		CacheReadTokens:     usage.cachedInput,
		CacheCreationTokens: usage.cacheWrite,
	}}
}

func ParseCurrent(value providerjson.Value) *Totals {
	usageFields, usageErr := value.Object("usage")
	if usageErr != nil {
		return &Totals{present: true, unreliable: true}
	} else if usage, ok := usageFields["usage"]; ok {
		totals, reliable := parseCurrentUsage(usage)
		totals.unreliable = !reliable
		return totals
	}
	return nil
}

func parseCurrentUsage(value providerjson.Value) (*Totals, bool) {
	usage := &Totals{present: true}
	fields, err := value.Object("input_tokens", "cached_input_tokens", "cache_write_input_tokens", "output_tokens", "reasoning_output_tokens")
	if err != nil {
		return usage, false
	}
	reliable := true
	known := 0
	usage.input, reliable = currentUsageCounter(fields, "input_tokens", reliable, &known)
	usage.cachedInput, reliable = currentUsageCounter(fields, "cached_input_tokens", reliable, &known)
	usage.cacheWrite, reliable = currentUsageCounter(fields, "cache_write_input_tokens", reliable, &known)
	usage.output, reliable = currentUsageCounter(fields, "output_tokens", reliable, &known)
	usage.reasoning, reliable = currentUsageCounter(fields, "reasoning_output_tokens", reliable, &known)
	if known == 0 {
		reliable = false
	}
	return usage, reliable
}

func currentUsageCounter(fields map[string]providerjson.Value, name string, reliable bool, known *int) (*int64, bool) {
	value, ok := fields[name]
	if !ok {
		return nil, reliable
	}
	(*known)++
	raw, err := value.Raw(64)
	if err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, false
	}
	var decoded int64
	if err = json.Unmarshal(raw, &decoded); err != nil || decoded < 0 {
		return nil, false
	}
	return &decoded, reliable
}

func (usage *Totals) Warning() []outputdiagnostic.OutputDiagnostic {
	if usage == nil || !usage.present || !usage.unreliable {
		return nil
	}
	return []outputdiagnostic.OutputDiagnostic{{
		Code:    "optional_usage_unavailable",
		Message: "Optional Codex usage could not be interpreted; the answer was assessed independently.",
		Field:   "usage",
	}}
}
