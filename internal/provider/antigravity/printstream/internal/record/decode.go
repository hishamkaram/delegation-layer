package record

import (
	"errors"
	"strconv"

	printcontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/contract"
	printenv "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/envelope"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
)

func Decode(document providerjson.Value) (printenv.Envelope, providerjson.Value, []outputdiagnostic.OutputDiagnostic, error) {
	var env printenv.Envelope
	fields, err := document.Object("status", "conversation_id", "response", "error")
	if err != nil {
		return env, providerjson.Value{}, nil, err
	}
	for _, name := range []string{"status", "conversation_id", "response"} {
		if _, ok := fields[name]; !ok {
			return env, providerjson.Value{}, nil, &fieldfault.FieldError{Code: "missing_control_field", Field: name, Offset: document.Start}
		}
	}
	env.Status, err = fields["status"].String(printenv.MaxSmallFieldBytes)
	if err != nil {
		return env, providerjson.Value{}, nil, err
	}
	env.StatusSeen = true
	env.ConversationID, err = fields["conversation_id"].String(printenv.MaxSmallFieldBytes)
	if err != nil {
		return env, providerjson.Value{}, nil, err
	}
	env.ConversationSeen = true
	response := fields["response"]
	env.ResponseNonWS, err = response.Nonblank()
	if err != nil {
		return env, providerjson.Value{}, nil, err
	}
	env.ResponseSeen = true
	env.ResponseEmpty = response.End-response.Start == 2
	authenticationError := false
	if value, ok := fields["error"]; ok {
		// Native error text is private evidence, not a public diagnostic excerpt.
		authenticationError, err = matchesExactString(value, printcontract.AuthenticationErrorText)
		if err != nil {
			return env, providerjson.Value{}, nil, err
		}
		env.ErrorSeen = true
	}
	env.AuthenticationUnavailable = env.Status == printcontract.StatusError && env.ConversationID == "" && env.ResponseEmpty && authenticationError
	var warnings []outputdiagnostic.OutputDiagnostic
	// Optional accounting cannot overrule valid task output. Parse known members
	// independently from authority fields so extensions and large metadata are skipped.
	optional, usageErr := document.Object("usage", "num_turns", "duration_seconds")
	if usageErr == nil {
		usageErr = recordOptionalUsage(&env, optional)
	}
	if usageErr != nil {
		var fieldError *fieldfault.FieldError
		if !errors.As(usageErr, &fieldError) {
			return env, providerjson.Value{}, nil, usageErr
		}
		env.Usage = nil
		env.NumTurns = nil
		env.DurationSeconds = nil
		warnings = []outputdiagnostic.OutputDiagnostic{{Code: "optional_usage_unavailable", Message: "Optional provider usage could not be interpreted; the answer was assessed independently.", Field: "usage", Event: 1}}
	}
	return env, response, warnings, nil
}

func recordOptionalUsage(env *printenv.Envelope, fields map[string]providerjson.Value) error {
	if value, ok := fields["num_turns"]; ok {
		var err error
		env.NumTurns, err = recordCounter(value)
		if err != nil {
			return err
		}
	}
	if value, ok := fields["duration_seconds"]; ok {
		var err error
		env.DurationSeconds, err = recordDuration(value)
		if err != nil {
			return err
		}
	}
	value, ok := fields["usage"]
	if ok {
		return recordUsage(env, value)
	}
	return nil
}

func recordUsage(env *printenv.Envelope, value providerjson.Value) error {
	if value.End-value.Start == 4 {
		data, e := value.Raw(4)
		if e != nil {
			return e
		}
		if string(data) == "null" {
			return nil
		}
	}
	usage, err := value.Object("input_tokens", "output_tokens", "thinking_tokens", "cache_read_tokens", "total_tokens")
	if err != nil {
		return err
	}
	usageRecord, err := recordUsageCounters(usage)
	if err != nil {
		return err
	}
	env.Usage = usageRecord
	return nil
}

func recordUsageCounters(usage map[string]providerjson.Value) (*printenv.UsageRecord, error) {
	recorded := &printenv.UsageRecord{}
	validCounter := false
	counters := []struct {
		name   string
		target **int64
	}{{"input_tokens", &recorded.InputTokens}, {"output_tokens", &recorded.OutputTokens}, {"thinking_tokens", &recorded.ThinkingTokens}, {"cache_read_tokens", &recorded.CacheReadTokens}, {"total_tokens", &recorded.TotalTokens}}
	for _, counter := range counters {
		if field, present := usage[counter.name]; present {
			value, err := recordCounter(field)
			if err != nil {
				return nil, err
			}
			*counter.target = value
			validCounter = validCounter || value != nil
		}
	}
	if !validCounter {
		return nil, nil
	}
	return recorded, nil
}

func recordDuration(value providerjson.Value) (*string, error) {
	data, err := value.Raw(printenv.MaxNumberBytes)
	if err != nil {
		return nil, err
	}
	if string(data) == "null" {
		return nil, nil
	}
	duration := string(data)
	if !printenv.ValidDurationNumber(duration) {
		return nil, &fieldfault.FieldError{Code: "invalid_optional_usage", Field: "duration_seconds", Offset: value.Start}
	}
	return &duration, nil
}

func recordCounter(value providerjson.Value) (*int64, error) {
	data, err := value.Raw(printenv.MaxNumberBytes)
	if err != nil {
		return nil, err
	}
	if string(data) == "null" {
		return nil, nil
	}
	counter, err := strconv.ParseInt(string(data), 10, 64)
	if err != nil || counter < 0 {
		return nil, &fieldfault.FieldError{Code: "invalid_optional_usage", Offset: value.Start}
	}
	return &counter, nil
}
