package usage_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

func usageOutcome() *taskoutcome.OutcomeRecord {
	return &taskoutcome.OutcomeRecord{
		SchemaVersion:  1,
		RootID:         "0123456789abcdef0123456789abcdef",
		TaskID:         "abcdef0123456789abcdef0123456789",
		SpecSHA256:     "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		MetaSHA256:     "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Verdict:        task.VerdictCommitted,
		EvidenceSHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Predicate:      predicateref.FixturePredicateRef(),
		Payload: taskpayload.PayloadDescriptor{
			Basename: "result.txt",
			Length:   2,
			SHA256:   taskdigest.ComputeSHA256([]byte("ok")),
		},
	}
}

func TestUsageMetadataPreservesMissingZeroAndExactNumbers(t *testing.T) {
	zero, output, thinking, total, cacheRead, cacheCreate, turns := int64(0), int64(25), int64(7), int64(32), int64(0), int64(3), int64(2)
	duration, cost, model := "1.250e+0", "0.000100", "provider-model"
	values := []taskusage.UsageMetadata{{
		Scope:               taskusage.UsageScopeConversationCumulative,
		Source:              taskusage.UsageSourceProviderEnvelope,
		Reliability:         taskusage.UsageReliabilityReported,
		Model:               &model,
		InputTokens:         &zero,
		OutputTokens:        &output,
		ThinkingTokens:      &thinking,
		TotalTokens:         &total,
		CacheReadTokens:     &cacheRead,
		CacheCreationTokens: &cacheCreate,
		NumTurns:            &turns,
		DurationSeconds:     &duration,
		EstimatedCostUSD:    &cost,
	}}
	if err := taskusage.ValidateUsageMetadataList(values); err != nil {
		t.Fatal(err)
	}
	encoded, err := controlrecord.MarshalCanonical(values)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(encoded, []byte(`"input_tokens":0`)) || !bytes.Contains(encoded, []byte(`"duration_seconds":"1.250e+0"`)) || !bytes.Contains(encoded, []byte(`"estimated_cost_usd":"0.000100"`)) {
		t.Fatalf("usage lost explicit zero or exact number spelling: %s", encoded)
	}
	if bytes.Contains(encoded, []byte(`"unreported_counter"`)) {
		t.Fatalf("unexpected usage field: %s", encoded)
	}
	var decoded []taskusage.UsageMetadata
	if err = controlrecord.DecodeStrict(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(values, decoded) {
		t.Fatalf("usage changed in strict round trip: %s", encoded)
	}
}

func TestUsageMetadataAcceptsExplicitNulls(t *testing.T) {
	data := []byte(`{"scope":"task","source":"provider-event","reliability":"reported","model":null,"input_tokens":null,"output_tokens":null,"thinking_tokens":null,"total_tokens":null,"cache_read_tokens":null,"cache_creation_tokens":null,"num_turns":null,"duration_seconds":null,"estimated_cost_usd":null}`)
	var value taskusage.UsageMetadata
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	if err := taskusage.ValidateUsageMetadata(&value); err != nil {
		t.Fatal(err)
	}
	if value.Model != nil || value.InputTokens != nil || value.DurationSeconds != nil {
		t.Fatal("explicit nulls were converted to available values")
	}
}

func TestUsageMetadataRejectsInvalidValues(t *testing.T) {
	negative := int64(-1)
	invalidModel := " model "
	invalidUTF8Model := string([]byte{'m', 'o', 0xff, 'd', 'e', 'l'})
	cases := []struct {
		name   string
		change func(*taskusage.UsageMetadata)
	}{
		{"scope", func(v *taskusage.UsageMetadata) { v.Scope = "assumed-task" }},
		{"source", func(v *taskusage.UsageMetadata) { v.Source = "estimated" }},
		{"reliability", func(v *taskusage.UsageMetadata) { v.Reliability = "certain" }},
		{"counter", func(v *taskusage.UsageMetadata) { v.InputTokens = &negative }},
		{"cache creation", func(v *taskusage.UsageMetadata) { v.CacheCreationTokens = &negative }},
		{"model", func(v *taskusage.UsageMetadata) { v.Model = &invalidModel }},
		{"invalid utf8 model", func(v *taskusage.UsageMetadata) { v.Model = &invalidUTF8Model }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			value := taskusage.UsageMetadata{Scope: taskusage.UsageScopeUnknown, Source: taskusage.UsageSourceProviderEnvelope, Reliability: taskusage.UsageReliabilityUnknown}
			tc.change(&value)
			if err := taskusage.ValidateUsageMetadata(&value); err == nil {
				t.Fatal("invalid usage metadata was accepted")
			}
			if err := taskinterpretation.ValidateInterpretation(taskinterpretation.Interpretation{Verdict: task.VerdictCommitted, Usage: []taskusage.UsageMetadata{value}}); err == nil {
				t.Fatal("invalid interpretation accounting was accepted")
			}
		})
	}
	for _, text := range []string{"", " 1", "01", "NaN", "Infinity", "-1", "-1e-999", "1e999", "1,2", "0x1", "1."} {
		t.Run("duration="+text, func(t *testing.T) {
			value := taskusage.UsageMetadata{Scope: taskusage.UsageScopeTask, Source: taskusage.UsageSourceProviderEvent, Reliability: taskusage.UsageReliabilityReported, DurationSeconds: &text}
			if err := taskusage.ValidateUsageMetadata(&value); err == nil {
				t.Fatal("invalid duration was accepted")
			}
		})
	}
	for _, text := range []string{"-0", "-0.0", "-0e999"} {
		t.Run("negative-zero="+text, func(t *testing.T) {
			value := taskusage.UsageMetadata{Scope: taskusage.UsageScopeTask, Source: taskusage.UsageSourceProviderEvent, Reliability: taskusage.UsageReliabilityReported, DurationSeconds: &text}
			if err := taskusage.ValidateUsageMetadata(&value); err != nil {
				t.Fatalf("negative zero should remain an accepted exact zero: %v", err)
			}
		})
	}
	if taskusage.ValidateUsageMetadata(nil) != nil {
		t.Fatal("absent usage was rejected")
	}
}

func TestUsageScopesRemainSeparateAcrossCumulativeReset(t *testing.T) {
	first, reset, mainAgent, wholeTree := int64(120), int64(3), int64(9), int64(15)
	values := []taskusage.UsageMetadata{
		{Scope: taskusage.UsageScopeConversationCumulative, Source: taskusage.UsageSourceProviderEnvelope, Reliability: taskusage.UsageReliabilityReported, TotalTokens: &first},
		{Scope: taskusage.UsageScopeConversationCumulative, Source: taskusage.UsageSourceProviderEnvelope, Reliability: taskusage.UsageReliabilityReported, TotalTokens: &reset},
		{Scope: taskusage.UsageScopeMainAgent, Source: taskusage.UsageSourceProviderEvent, Reliability: taskusage.UsageReliabilityReported, TotalTokens: &mainAgent},
		{Scope: taskusage.UsageScopeWholeTree, Source: taskusage.UsageSourceProviderEvent, Reliability: taskusage.UsageReliabilityReported, TotalTokens: &wholeTree},
	}
	if err := taskusage.ValidateUsageMetadataList(values); err != nil {
		t.Fatal(err)
	}
	if *values[0].TotalTokens != 120 || *values[1].TotalTokens != 3 || len(values) != 4 {
		t.Fatal("usage records were treated as a delta or merged total")
	}
	other := usageOutcome()
	other.Usage = taskusage.CloneUsageMetadata(values)
	if !taskoutcome.CompareOutcomes(&taskoutcome.OutcomeRecord{Usage: nil}, &taskoutcome.OutcomeRecord{Usage: []taskusage.UsageMetadata{}}) {
		t.Fatal("nil and empty usage did not compare as equivalent")
	}
	if !taskoutcome.CompareOutcomes(&taskoutcome.OutcomeRecord{Usage: values}, &taskoutcome.OutcomeRecord{Usage: other.Usage}) {
		t.Fatal("equal independent usage records compared unequal")
	}
	*other.Usage[1].TotalTokens = 4
	if taskoutcome.CompareOutcomes(&taskoutcome.OutcomeRecord{Usage: values}, &taskoutcome.OutcomeRecord{Usage: other.Usage}) {
		t.Fatal("usage value change was ignored by semantic equality")
	}
}

func TestOldOutcomesOmitUsageAndRemainStrictlyReadable(t *testing.T) {
	outcome := usageOutcome()
	if err := taskoutcome.ValidateOutcomeRecord(outcome); err != nil {
		t.Fatal(err)
	}
	encoded, err := controlrecord.MarshalCanonical(outcome)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte(`"usage"`)) {
		t.Fatalf("old outcome acquired an empty usage field: %s", encoded)
	}
	var decoded taskoutcome.OutcomeRecord
	if err = controlrecord.DecodeStrict(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Usage != nil || !taskoutcome.CompareOutcomes(outcome, &decoded) {
		t.Fatal("old outcome did not retain nil usage semantics")
	}
	empty := *outcome
	empty.Usage = []taskusage.UsageMetadata{}
	if !taskoutcome.CompareOutcomes(outcome, &empty) {
		t.Fatal("empty usage was not equivalent to omitted usage")
	}
}

func TestCloneUsageMetadataDeepCopiesEveryPointer(t *testing.T) {
	model, input, output, thinking, total, read, creation, turns := "model", int64(1), int64(2), int64(3), int64(4), int64(5), int64(6), int64(7)
	duration, cost := "2.5", "0.5"
	original := []taskusage.UsageMetadata{{Scope: taskusage.UsageScopeTask, Source: taskusage.UsageSourceProviderEnvelope, Reliability: taskusage.UsageReliabilityReported, Model: &model, InputTokens: &input, OutputTokens: &output, ThinkingTokens: &thinking, TotalTokens: &total, CacheReadTokens: &read, CacheCreationTokens: &creation, NumTurns: &turns, DurationSeconds: &duration, EstimatedCostUSD: &cost}}
	copy := taskusage.CloneUsageMetadata(original)
	if !reflect.DeepEqual(original, copy) {
		t.Fatal("cloned usage changed values")
	}
	model = "changed"
	input, output, thinking, total, read, creation, turns = 11, 12, 13, 14, 15, 16, 17
	duration, cost = "3.5", "1.5"
	if *copy[0].Model != "model" || *copy[0].InputTokens != 1 || *copy[0].OutputTokens != 2 || *copy[0].ThinkingTokens != 3 || *copy[0].TotalTokens != 4 || *copy[0].CacheReadTokens != 5 || *copy[0].CacheCreationTokens != 6 || *copy[0].NumTurns != 7 || *copy[0].DurationSeconds != "2.5" || *copy[0].EstimatedCostUSD != "0.5" {
		t.Fatal("cloned usage retained pointer aliases")
	}
}
