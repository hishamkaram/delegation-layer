package result

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/provider/claude/accounting"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	cllegacy "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/legacywire"
)

// Legacy decodes the retained JSON representation.
func Legacy(fields map[string]json.RawMessage, initSessionID string) (Record, error) {
	subtype, isError, sessionID, err := decodeResultHeader(fields, initSessionID)
	if err != nil {
		return Record{}, err
	}
	answer, answerSeen, stopReason, stopReasonSeen, stopReasonNull, diagnostic, errorsPresent, err := decodeResultText(fields)
	if err != nil {
		return Record{}, err
	}
	metadata, err := accounting.ParseLegacy(fields)
	if err != nil {
		return Record{}, err
	}
	if err := validatePermissionDenials(fields); err != nil {
		return Record{}, err
	}
	return Record{
		SessionID: sessionID, Subtype: subtype, IsError: isError, IsErrorSeen: true,
		Answer: answer, AnswerSeen: answerSeen, StopReason: stopReason,
		StopReasonSeen: stopReasonSeen, StopReasonNull: stopReasonNull,
		Diagnostic: diagnostic, ErrorsPresent: errorsPresent, Usage: metadata,
	}, nil
}

func decodeResultHeader(fields map[string]json.RawMessage, initSessionID string) (string, bool, string, error) {
	subtype, err := cllegacy.RequiredString(fields, "subtype")
	if err != nil {
		return "", false, "", errors.New("result subtype is missing or not a string")
	}
	if _, known := knownResultSubtypes[subtype]; !known {
		return "", false, "", errors.New("unknown result subtype: " + subtype)
	}
	isError, err := cllegacy.RequiredBool(fields, "is_error")
	if err != nil {
		return "", false, "", errors.New("result is_error is missing or not a boolean")
	}
	sessionID, err := cllegacy.RequiredString(fields, "session_id")
	if err != nil || !clcontract.ValidSessionID(sessionID) || sessionID != initSessionID {
		return "", false, "", errors.New("result session identity conflicts with system/init")
	}
	if err := validateResultFlags(subtype, isError); err != nil {
		return "", false, "", err
	}
	return subtype, isError, sessionID, nil
}

func validateResultFlags(subtype string, isError bool) error {
	if subtype == Success && isError {
		return errors.New("successful result has is_error=true")
	}
	if subtype != Success && !isError {
		return errors.New("error result has is_error=false")
	}
	return nil
}

func decodeResultText(fields map[string]json.RawMessage) (string, bool, string, bool, bool, string, bool, error) {
	answer, answerSeen, err := cllegacy.OptionalStringField(fields, "result")
	if err != nil {
		return "", false, "", false, false, "", false, errors.New("result answer is not a string")
	}
	stopReason, stopReasonSeen, stopReasonNull, err := cllegacy.OptionalStringOrNull(fields, "stop_reason")
	if err != nil {
		return "", false, "", false, false, "", false, errors.New("result stop_reason is not a string or null")
	}
	diagnostic, errorsPresent, err := resultDiagnostic(fields)
	if err != nil {
		return "", false, "", false, false, "", false, err
	}
	return answer, answerSeen, stopReason, stopReasonSeen, stopReasonNull, diagnostic, errorsPresent, nil
}

func resultDiagnostic(fields map[string]json.RawMessage) (string, bool, error) {
	raw, ok := fields["errors"]
	if !ok {
		return "", false, nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", false, errors.New("result errors must be an array of strings")
	}
	var diagnostics []json.RawMessage
	if err := json.Unmarshal(raw, &diagnostics); err != nil || diagnostics == nil {
		return "", false, errors.New("result errors are not an array of strings")
	}
	firstDiagnostic := ""
	for _, rawDiagnostic := range diagnostics {
		diagnostic, err := cllegacy.DecodeString(rawDiagnostic)
		if err != nil {
			return "", false, errors.New("result error diagnostic is invalid")
		}
		if !validDiagnostic(diagnostic) {
			return "", false, errors.New("result error diagnostic is invalid")
		}
		if firstDiagnostic == "" && strings.TrimSpace(diagnostic) != "" {
			firstDiagnostic = diagnostic
		}
	}
	return firstDiagnostic, len(diagnostics) != 0, nil
}

func validatePermissionDenials(fields map[string]json.RawMessage) error {
	raw, ok := fields["permission_denials"]
	if !ok {
		return nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errors.New("result permission_denials must be an array")
	}
	var denials []json.RawMessage
	if err := json.Unmarshal(raw, &denials); err != nil || denials == nil {
		return errors.New("result permission_denials are not an array")
	}
	for _, rawDenial := range denials {
		var denial map[string]json.RawMessage
		if err := json.Unmarshal(rawDenial, &denial); err != nil || denial == nil {
			return errors.New("result permission_denials entry is not an object")
		}
	}
	return nil
}
