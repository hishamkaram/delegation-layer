package accounting

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

const MaxRows = 1024

// Totals mirrors one completed assistant message's provider accounting
// that Pi exposes on JSON events. Missing counters remain nil; no total is
// synthesized. A run can contain several assistant messages when tools are
// used, so the parser retains one row per completed message.
type Totals struct {
	present       bool
	unreliable    bool
	input         *int64
	output        *int64
	thinking      *int64
	total         *int64
	cacheRead     *int64
	cacheCreation *int64
}

func ParseLegacy(fields map[string]json.RawMessage) (*Totals, error) {
	raw, ok := fields["usage"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var usageFields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &usageFields); err != nil || usageFields == nil {
		return nil, errors.New("pi usage is not an object")
	}
	usage := &Totals{present: true}
	var err error
	if usage.input, err = optionalCounter(usageFields, "input_tokens", "inputTokens", "input"); err != nil {
		return nil, fmt.Errorf("pi usage input: %w", err)
	}
	if usage.output, err = optionalCounter(usageFields, "output_tokens", "outputTokens", "output"); err != nil {
		return nil, fmt.Errorf("pi usage output: %w", err)
	}
	if usage.thinking, err = optionalCounter(usageFields, "thinking_tokens", "thinkingTokens", "thinking"); err != nil {
		return nil, fmt.Errorf("pi usage thinking: %w", err)
	}
	if usage.total, err = optionalCounter(usageFields, "total_tokens", "totalTokens", "total"); err != nil {
		return nil, fmt.Errorf("pi usage total: %w", err)
	}
	if usage.cacheRead, err = optionalCounter(usageFields, "cache_read_input_tokens", "cacheReadInputTokens", "cacheRead"); err != nil {
		return nil, fmt.Errorf("pi usage cache read: %w", err)
	}
	if usage.cacheCreation, err = optionalCounter(usageFields, "cache_creation_input_tokens", "cacheCreationInputTokens", "cacheWrite"); err != nil {
		return nil, fmt.Errorf("pi usage cache creation: %w", err)
	}
	return usage, nil
}

func optionalCounter(fields map[string]json.RawMessage, names ...string) (*int64, error) {
	var raw json.RawMessage
	for _, name := range names {
		if candidate, ok := fields[name]; ok {
			raw = candidate
			break
		}
	}
	if raw == nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var value int64
	if err := json.Unmarshal(raw, &value); err != nil || value < 0 {
		return nil, errors.New("counter is not a nonnegative integer")
	}
	return &value, nil
}

func (rows Rows) Records(reliability string) []taskusage.UsageMetadata {
	if rows.unreliable {
		reliability = taskusage.UsageReliabilityUnreliable
	}
	if len(rows.totals) == 0 {
		return nil
	}
	result := make([]taskusage.UsageMetadata, 0, len(rows.totals))
	for _, usage := range rows.totals {
		if usage == nil || !usage.present {
			continue
		}
		result = append(result, taskusage.UsageMetadata{
			// Pi reports usage per assistant message, not a conversation
			// total. Keep that distinction explicit rather than synthesizing
			// a sum across tool turns or resumed sessions.
			Scope:               taskusage.UsageScopeUnknown,
			Source:              taskusage.UsageSourceProviderEvent,
			Reliability:         reliability,
			InputTokens:         usage.input,
			OutputTokens:        usage.output,
			ThinkingTokens:      usage.thinking,
			TotalTokens:         usage.total,
			CacheReadTokens:     usage.cacheRead,
			CacheCreationTokens: usage.cacheCreation,
		})
	}
	return result
}

// Rows retains bounded per-message totals. Invalid optional telemetry
// remains unreliable even when another message reports usable counters.
type Rows struct {
	totals     []*Totals
	unreliable bool
}

func (rows Rows) Len() int { return len(rows.totals) }

func (rows *Rows) AppendLegacy(usage *Totals) error {
	if usage == nil {
		return nil
	}
	if rows.Len() >= MaxRows {
		return fmt.Errorf("usage row bound exceeded (%d)", MaxRows)
	}
	rows.totals = append(rows.totals, usage)
	return nil
}

// Observe applies interim message reliability without counting another row.
func (rows *Rows) Observe(usage *Totals) {
	if usage != nil && usage.unreliable {
		rows.unreliable = true
	}
}

// Current usage is optional provider telemetry. Keep a bounded receipt for
// usable rows, but never turn an unreliable usage overflow into a malformed
// answer.
func (rows *Rows) AppendCurrent(usage *Totals) {
	if usage == nil {
		return
	}
	rows.Observe(usage)
	if rows.Len() >= MaxRows {
		rows.unreliable = true
		return
	}
	rows.totals = append(rows.totals, usage)
}

func ParseCurrent(value providerjson.Value) *Totals {
	fields, err := value.Object("usage")
	if err != nil {
		return &Totals{present: true, unreliable: true}
	}
	usage, reliable := parsePiCurrentUsage(fields["usage"])
	if usage != nil {
		usage.unreliable = !reliable
	}
	return usage
}

func parsePiCurrentUsage(value providerjson.Value) (*Totals, bool) {
	if value.Reader == nil {
		return nil, true
	}
	usage := &Totals{present: true}
	if providerjson.IsBoundedNull(value) {
		return usage, false
	}
	fields, err := value.Object("input_tokens", "inputTokens", "input", "output_tokens", "outputTokens", "output", "thinking_tokens", "thinkingTokens", "thinking", "total_tokens", "totalTokens", "total", "cache_read_input_tokens", "cacheReadInputTokens", "cacheRead", "cache_creation_input_tokens", "cacheCreationInputTokens", "cacheWrite")
	if err != nil {
		return usage, false
	}
	reliable := true
	known := 0
	usage.input, reliable = piCurrentUsageCounter(fields, reliable, &known, "input_tokens", "inputTokens", "input")
	usage.output, reliable = piCurrentUsageCounter(fields, reliable, &known, "output_tokens", "outputTokens", "output")
	usage.thinking, reliable = piCurrentUsageCounter(fields, reliable, &known, "thinking_tokens", "thinkingTokens", "thinking")
	usage.total, reliable = piCurrentUsageCounter(fields, reliable, &known, "total_tokens", "totalTokens", "total")
	usage.cacheRead, reliable = piCurrentUsageCounter(fields, reliable, &known, "cache_read_input_tokens", "cacheReadInputTokens", "cacheRead")
	usage.cacheCreation, reliable = piCurrentUsageCounter(fields, reliable, &known, "cache_creation_input_tokens", "cacheCreationInputTokens", "cacheWrite")
	if known == 0 {
		reliable = false
	}
	return usage, reliable
}

func piCurrentUsageCounter(fields map[string]providerjson.Value, reliable bool, known *int, names ...string) (*int64, bool) {
	for _, name := range names {
		if value, ok := fields[name]; ok {
			(*known)++
			if providerjson.IsBoundedNull(value) {
				return nil, false
			}
			raw, err := value.Raw(64)
			if err != nil {
				return nil, false
			}
			number, err := strconv.ParseInt(string(bytes.TrimSpace(raw)), 10, 64)
			if err != nil || number < 0 {
				return nil, false
			}
			return &number, reliable
		}
	}
	return nil, reliable
}

func (rows Rows) Warning() []outputdiagnostic.OutputDiagnostic {
	if !rows.unreliable {
		return nil
	}
	return []outputdiagnostic.OutputDiagnostic{{
		Code:    "optional_usage_unavailable",
		Message: "Optional Pi usage could not be interpreted; the answer was assessed independently.",
		Field:   "usage",
	}}
}
