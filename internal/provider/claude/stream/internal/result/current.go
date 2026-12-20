package result

import (
	"errors"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/provider/claude/accounting"
	answertext "github.com/hishamkaram/delegation-layer/internal/provider/claude/answer"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// Current decodes one current result. failedRequests is the
// immutable policy's choice for a documented failed final request.
func Current(fields map[string]providerjson.Value, initSessionID string, value providerjson.Value, failedRequests bool) (Record, error) {
	subtype, isError, sessionID, err := decodeClaudeCurrentResultIdentity(fields, initSessionID, failedRequests)
	if err != nil {
		return Record{}, err
	}
	result := Record{SessionID: sessionID, Subtype: subtype, IsError: isError, IsErrorSeen: true}
	if answerErr := applyClaudeCurrentResultAnswer(&result, fields); answerErr != nil {
		return Record{}, answerErr
	}
	if stopErr := applyClaudeCurrentResultStopReason(&result, fields); stopErr != nil {
		return Record{}, stopErr
	}
	diagnostic, errorsPresent, err := decodeClaudeCurrentDiagnostics(fields)
	if err != nil {
		return Record{}, err
	}
	result.Diagnostic = diagnostic
	result.ErrorsPresent = errorsPresent
	if err := validateClaudeCurrentPermissionDenials(fields); err != nil {
		return Record{}, err
	}
	result.Usage = accounting.ParseCurrent(value)
	return result, nil
}

func decodeClaudeCurrentResultIdentity(fields map[string]providerjson.Value, initSessionID string, failedRequests bool) (string, bool, string, error) {
	subtype, err := streamfield.RequiredText(fields, "subtype", 128)
	if err != nil {
		return "", false, "", errors.New("result subtype is missing or not a string")
	}
	if _, known := knownResultSubtypes[subtype]; !known {
		return "", false, "", errors.New("unknown result subtype: " + subtype)
	}
	isError, err := streamfield.RequiredBool(fields, "is_error")
	if err != nil {
		return "", false, "", errors.New("result is_error is missing or not a boolean")
	}
	sessionID, err := streamfield.RequiredString(fields, "session_id", 128)
	if err != nil || !clcontract.ValidSessionID(sessionID) || sessionID != initSessionID {
		return "", false, "", errors.New("result session identity conflicts with system/init")
	}
	if failedRequests && subtype == Success && isError {
		// The documented failed final request reports subtype success; the
		// result refusal classifies it as a provider failure.
		return subtype, isError, sessionID, nil
	}
	if flagErr := validateResultFlags(subtype, isError); flagErr != nil {
		return "", false, "", flagErr
	}
	return subtype, isError, sessionID, nil
}

func applyClaudeCurrentResultAnswer(result *Record, fields map[string]providerjson.Value) error {
	if answer, present := fields["result"]; present {
		if providerjson.IsBoundedNull(answer) {
			return errors.New("result answer is not a string")
		}
		summary, summaryErr := answertext.Summarize(answer, true)
		if summaryErr != nil || summary.HasNUL() {
			return errors.New("result answer is not a string")
		}
		result.AnswerSeen = true
		result.CurrentAnswer = summary
		result.CurrentAnswerSet = true
	}
	return nil
}

func applyClaudeCurrentResultStopReason(result *Record, fields map[string]providerjson.Value) error {
	if stop, present := fields["stop_reason"]; present {
		if providerjson.IsBoundedNull(stop) {
			result.StopReasonSeen = true
			result.StopReasonNull = true
		} else {
			stopReason, stringErr := stop.String(128)
			if stringErr != nil {
				return errors.New("result stop_reason is not a string or null")
			}
			result.StopReasonSeen = true
			result.StopReason = stopReason
		}
	}
	return nil
}

func decodeClaudeCurrentDiagnostics(fields map[string]providerjson.Value) (string, bool, error) {
	value, ok := fields["errors"]
	if !ok {
		return "", false, nil
	}
	if providerjson.IsBoundedNull(value) {
		return "", false, errors.New("result errors must be an array of strings")
	}
	first := ""
	count := 0
	if err := value.Array(func(element providerjson.Value) error {
		count++
		text, err := element.String(clcontract.MaxEventLineBytes)
		if err != nil || !validDiagnostic(text) {
			return errors.New("result error diagnostic is invalid")
		}
		if first == "" && strings.TrimSpace(text) != "" {
			first = text
		}
		return nil
	}); err != nil {
		return "", false, errors.New("result errors are not an array of strings")
	}
	return first, count != 0, nil
}

func validateClaudeCurrentPermissionDenials(fields map[string]providerjson.Value) error {
	value, ok := fields["permission_denials"]
	if !ok {
		return nil
	}
	if providerjson.IsBoundedNull(value) {
		return errors.New("result permission_denials must be an array")
	}
	if err := value.Array(func(element providerjson.Value) error {
		if providerjson.IsBoundedNull(element) {
			return errors.New("result permission_denials entry is not an object")
		}
		_, err := element.Object()
		if err != nil {
			return errors.New("result permission_denials entry is not an object")
		}
		return nil
	}); err != nil {
		return errors.New("result permission_denials are not an array")
	}
	return nil
}
