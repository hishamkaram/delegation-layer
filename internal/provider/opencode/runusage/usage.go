package runusage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"

	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

type Totals struct {
	present    bool
	input      *int64
	output     *int64
	reasoning  *int64
	total      *int64
	cacheRead  *int64
	cacheWrite *int64
	cost       *string
}

func ParseLegacy(part map[string]json.RawMessage) (*Totals, error) {
	usage := &Totals{}
	if err := parseTokenUsage(part, usage); err != nil {
		return nil, err
	}
	if err := parseCost(part, usage); err != nil {
		return nil, err
	}
	if !usage.present {
		return nil, nil
	}
	return usage, nil
}

func parseTokenUsage(part map[string]json.RawMessage, usage *Totals) error {
	rawTokens, present := part["tokens"]
	if !present || bytes.Equal(bytes.TrimSpace(rawTokens), []byte("null")) {
		return nil
	}
	fields, err := decodeObject(rawTokens, "step_finish tokens")
	if err != nil {
		return err
	}
	usage.present = true
	for _, counter := range []struct {
		name   string
		target **int64
	}{
		{name: "input", target: &usage.input},
		{name: "output", target: &usage.output},
		{name: "reasoning", target: &usage.reasoning},
		{name: "total", target: &usage.total},
	} {
		value, counterErr := optionalNonnegativeInt(fields, counter.name)
		if counterErr != nil {
			return counterErr
		}
		*counter.target = value
	}
	return parseCacheUsage(fields, usage)
}

func parseCacheUsage(fields map[string]json.RawMessage, usage *Totals) error {
	rawCache, present := fields["cache"]
	if !present || bytes.Equal(bytes.TrimSpace(rawCache), []byte("null")) {
		return nil
	}
	cache, err := decodeObject(rawCache, "step_finish tokens.cache")
	if err != nil {
		return err
	}
	for _, counter := range []struct {
		name   string
		target **int64
	}{
		{name: "read", target: &usage.cacheRead},
		{name: "write", target: &usage.cacheWrite},
	} {
		value, counterErr := optionalNonnegativeInt(cache, counter.name)
		if counterErr != nil {
			return counterErr
		}
		*counter.target = value
	}
	return nil
}

func parseCost(part map[string]json.RawMessage, usage *Totals) error {
	rawCost, present := part["cost"]
	if !present || bytes.Equal(bytes.TrimSpace(rawCost), []byte("null")) {
		return nil
	}
	cost, err := decimalNumber(rawCost)
	if err != nil {
		return err
	}
	usage.cost = &cost
	usage.present = true
	return nil
}

func decodeObject(raw json.RawMessage, name string) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, errors.New(name + " is not an object")
	}
	return fields, nil
}

func optionalNonnegativeInt(fields map[string]json.RawMessage, name string) (*int64, error) {
	raw, ok := fields[name]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	var value int64
	if err := json.Unmarshal(raw, &value); err != nil || value < 0 {
		return nil, fmt.Errorf("usage %s is not a nonnegative integer", name)
	}
	return &value, nil
}

func decimalNumber(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
		return "", errors.New("step_finish cost is not a JSON number")
	}
	var number json.Number
	if err := json.Unmarshal(trimmed, &number); err != nil || number.String() == "" {
		return "", errors.New("step_finish cost is not a number")
	}
	value := number.String()
	if err := taskusage.ValidateUsageMetadata(&taskusage.UsageMetadata{
		Scope: taskusage.UsageScopeConversationCumulative, Source: taskusage.UsageSourceProviderEvent,
		Reliability: taskusage.UsageReliabilityReported, EstimatedCostUSD: &value,
	}); err != nil {
		return "", fmt.Errorf("step_finish cost: %w", err)
	}
	return value, nil
}

func Records(usages []*Totals, reliability string) []taskusage.UsageMetadata {
	if len(usages) == 0 {
		return nil
	}
	result := make([]taskusage.UsageMetadata, 0, len(usages))
	for _, usage := range usages {
		if usage == nil || !usage.present {
			continue
		}
		result = append(result, taskusage.UsageMetadata{
			// OpenCode reports one step's accounting here. It is not a
			// conversation total, and the adapter intentionally does not add
			// overlapping values across steps or resumed invocations.
			Scope:               taskusage.UsageScopeUnknown,
			Source:              taskusage.UsageSourceProviderEvent,
			Reliability:         reliability,
			InputTokens:         usage.input,
			OutputTokens:        usage.output,
			ThinkingTokens:      usage.reasoning,
			TotalTokens:         usage.total,
			CacheReadTokens:     usage.cacheRead,
			CacheCreationTokens: usage.cacheWrite,
			EstimatedCostUSD:    usage.cost,
		})
	}
	return result
}

func ParseCurrent(part map[string]providerjson.Value) (*Totals, bool) {
	usage := &Totals{}
	reliable := true
	known := 0
	if tokens, present := part["tokens"]; present {
		usage.present = true
		reliable = parseOpenCodeCurrentTokenUsage(usage, tokens, reliable, &known)
	}
	if cost, present := part["cost"]; present {
		usage.present = true
		reliable = parseOpenCodeCurrentCost(usage, cost, reliable, &known)
	}
	if !usage.present {
		return nil, true
	}
	if known == 0 {
		reliable = false
	}
	return usage, reliable
}

func parseOpenCodeCurrentTokenUsage(usage *Totals, tokens providerjson.Value, reliable bool, known *int) bool {
	if providerjson.IsBoundedNull(tokens) {
		return false
	}
	fields, err := tokens.Object("input", "output", "reasoning", "total", "cache")
	if err != nil {
		return false
	}
	usage.input, reliable = openCodeCurrentCounter(fields, reliable, known, "input")
	usage.output, reliable = openCodeCurrentCounter(fields, reliable, known, "output")
	usage.reasoning, reliable = openCodeCurrentCounter(fields, reliable, known, "reasoning")
	usage.total, reliable = openCodeCurrentCounter(fields, reliable, known, "total")
	if cache, present := fields["cache"]; present {
		reliable = parseOpenCodeCurrentCacheUsage(usage, cache, reliable, known)
	}
	return reliable
}

func parseOpenCodeCurrentCacheUsage(usage *Totals, cache providerjson.Value, reliable bool, known *int) bool {
	if providerjson.IsBoundedNull(cache) {
		(*known)++
		return false
	}
	fields, err := cache.Object("read", "write")
	if err != nil {
		return false
	}
	usage.cacheRead, reliable = openCodeCurrentCounter(fields, reliable, known, "read")
	usage.cacheWrite, reliable = openCodeCurrentCounter(fields, reliable, known, "write")
	return reliable
}

func parseOpenCodeCurrentCost(usage *Totals, cost providerjson.Value, reliable bool, known *int) bool {
	if providerjson.IsBoundedNull(cost) {
		return false
	}
	raw, err := cost.Raw(128)
	if err != nil {
		return false
	}
	text := string(bytes.TrimSpace(raw))
	if _, err := decimalNumber(json.RawMessage([]byte(text))); err != nil {
		return false
	}
	usage.cost = &text
	(*known)++
	return reliable
}

func openCodeCurrentCounter(fields map[string]providerjson.Value, reliable bool, known *int, name string) (*int64, bool) {
	value, ok := fields[name]
	if !ok {
		return nil, reliable
	}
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

// Unavailable records that telemetry existed but could not be decoded.
func Unavailable() *Totals { return &Totals{present: true} }
