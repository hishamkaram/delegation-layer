// Package accounting reads the optional usage of an ACP prompt response. ACP does
// not say what the counters cover, so their scope is always unknown.
package accounting

import (
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

// Usage is the optional accounting reported by the terminal prompt
// response. Absent counters stay nil; malformed usage is ignored and
// reported as unavailable rather than deciding the turn.
type Usage struct {
	present bool
	invalid bool
	metrics taskusage.UsageMetadata
}

var counterNames = []string{"inputTokens", "outputTokens", "totalTokens", "thoughtTokens", "cachedReadTokens", "cachedWriteTokens"}

func Parse(value providerjson.Value) Usage {
	if raw, err := value.Raw(len("null")); err == nil && string(raw) == "null" {
		return Usage{}
	}
	usage := Usage{present: true}
	fields, err := value.Object(counterNames...)
	if err != nil {
		usage.invalid = true
		return usage
	}
	metrics := taskusage.UsageMetadata{Scope: taskusage.UsageScopeUnknown, Source: taskusage.UsageSourceProviderEnvelope}
	targets := []**int64{&metrics.InputTokens, &metrics.OutputTokens, &metrics.TotalTokens, &metrics.ThinkingTokens, &metrics.CacheReadTokens, &metrics.CacheCreationTokens}
	for index, name := range counterNames {
		counter, present := fields[name]
		if !present {
			continue
		}
		parsed, ok := parseCounter(counter)
		if !ok {
			usage.invalid = true
			return usage
		}
		*targets[index] = parsed
	}
	usage.metrics = metrics
	return usage
}

// parseCounter accepts a nonnegative integer or null.
func parseCounter(value providerjson.Value) (*int64, bool) {
	raw, err := value.Raw(32)
	if err != nil {
		return nil, false
	}
	if string(raw) == "null" {
		return nil, true
	}
	parsed, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || parsed < 0 {
		return nil, false
	}
	return &parsed, true
}

// Records returns the usage view with reliability, or none when the native
// response reported no valid usage.
func (u Usage) Records(reliability string) []taskusage.UsageMetadata {
	if !u.present || u.invalid {
		return nil
	}
	metrics := u.metrics
	metrics.Reliability = reliability
	return []taskusage.UsageMetadata{metrics}
}

// Warning reports usage that the named provider sent in an unusable form.
func (usage Usage) Warning(provider string) []outputdiagnostic.OutputDiagnostic {
	if !usage.present || !usage.invalid {
		return nil
	}
	return []outputdiagnostic.OutputDiagnostic{{
		Code:    "optional_usage_unavailable",
		Message: "Optional " + provider + " usage could not be interpreted; the answer was assessed independently.",
		Field:   "usage",
	}}
}
