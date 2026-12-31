package stream

import (
	"errors"
	"fmt"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clwire "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// The completion policy owns the wire projection too: event selection, init
// decoding, and repeated-init comparison change together under one immutable
// predicate identity. Ordinary print, CCR, interactive live decoding, and
// sealed replay all reach them through the reducer of their admitted policy;
// frozen policies keep the strict projection they were sealed under.

// advisoryWire reports whether the immutable policy reads the advisory wire.
func (a *completionAttribution) advisoryWire() bool { return a != nil && a.advisory }

// decodeEvent is the one record projection of the immutable policy.
func (a *completionAttribution) decodeEvent(value providerjson.Value) (clwire.Event, error) {
	if a.acceptsGuidance() {
		return clwire.DecodeGuidance(value)
	}
	if a.advisoryWire() {
		return clwire.DecodeAdvisory(value)
	}
	return clwire.DecodeStrict(value)
}

// decodeInit decodes one system/init under the immutable policy. The advisory
// policy reads only the session and the requested native permission as
// authority and retains a valid model name for usage; every other init field
// is advisory and never defaulted.
func (a *completionAttribution) decodeInit(fields map[string]providerjson.Value, mode string) (initState, error) {
	if !a.advisoryWire() {
		return decodeClaudeCurrentInit(fields, mode)
	}
	sessionID, err := decodeClaudeInitSession(fields)
	if err != nil {
		return initState{}, err
	}
	permission, err := decodeClaudeInitPermission(fields, mode)
	if err != nil {
		return initState{}, err
	}
	return initState{sessionID: sessionID, permission: permission, model: advisoryClaudeInitModel(fields), noQuestions: a.acceptsGuidance() && lacksQuestionTool(fields)}, nil
}

// sameInit compares a repeated system/init with the initial one: the advisory
// policy compares its authority only, the frozen policies every field.
func (a *completionAttribution) sameInit(left, right initState) bool {
	if a.advisoryWire() {
		return left.sessionID == right.sessionID && left.permission == right.permission
	}
	return sameClaudeInit(left, right)
}

func decodeClaudeInitSession(fields map[string]providerjson.Value) (string, error) {
	sessionID, err := streamfield.RequiredString(fields, "session_id", 128)
	if err != nil || !clcontract.ValidSessionID(sessionID) {
		return "", errors.New("system/init session_id is not a UUID")
	}
	return sessionID, nil
}

func decodeClaudeInitPermission(fields map[string]providerjson.Value, mode string) (string, error) {
	permission, err := streamfield.RequiredText(fields, "permissionMode", 128)
	if err != nil {
		return "", err
	}
	wantPermission := "plan"
	if mode == clcontract.WorkspaceWriteMode {
		wantPermission = "bypassPermissions"
	} else if mode != clcontract.Mode {
		return "", fmt.Errorf("unsupported Claude permission mode %q", mode)
	}
	if permission != wantPermission {
		return "", fmt.Errorf("system/init permissionMode is not %s", wantPermission)
	}
	return permission, nil
}

// advisoryClaudeInitModel returns a valid model name, or nothing for a
// missing or malformed advisory value.
func advisoryClaudeInitModel(fields map[string]providerjson.Value) string {
	model, present, err := streamfield.OptionalString(fields, "model", streamfield.MaxModelNameBytes)
	if err != nil || !present || !streamfield.ValidModelName(model) {
		return ""
	}
	return model
}

// lacksQuestionTool reports a well-formed tool list without the question tool.
// A missing or malformed list says nothing, so questions stay available.
func lacksQuestionTool(fields map[string]providerjson.Value) bool {
	tools, ok := fields["tools"]
	if !ok || providerjson.IsBoundedNull(tools) {
		return false
	}
	found := false
	err := tools.Array(func(element providerjson.Value) error {
		name, nameErr := element.String(streamfield.MaxModelNameBytes)
		found = found || name == questionTool
		return nameErr
	})
	return err == nil && !found
}
