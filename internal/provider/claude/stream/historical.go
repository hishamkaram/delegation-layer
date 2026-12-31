package stream

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	cllegacy "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/legacywire"
	clmessage "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/internal/message"
	clresult "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/internal/result"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

type eventState struct {
	mode             string
	strict           bool
	nativeHistorical bool
	current          bool
	initSeen         bool
	init             initState

	// observedSessionID binds identities on every event, including events that
	// arrive before system/init.  A later init cannot make an earlier
	// conflicting session identity disappear.
	observedSessionID string

	resultSeen bool
	result     clresult.Record

	// attribution is nil for every single-result policy and owns follow-up
	// cycle state for the attributed current policy.
	attribution *completionAttribution

	semanticErr error
}

type initState struct {
	sessionID      string
	version        string
	cwd            string
	permission     string
	apiKeySource   string
	model          string
	tools          []string
	mcpServerCount int
	// noQuestions is set only by the guidance policy.
	noQuestions bool
}

func (s *eventState) markSemantic(reason string) {
	if s.semanticErr == nil {
		s.semanticErr = fmt.Errorf("invalid Claude stream-json evidence: %s", reason)
	}
}

func (s eventState) semanticFault() bool { return s.semanticErr != nil }

func parseLegacyStdoutForMode(reader io.Reader, mode string) (eventState, error) {
	return parseStdoutForModeWithPolicy(reader, mode, true)
}

func parseHistoricalNativeStdoutForMode(reader io.Reader, mode string) (eventState, error) {
	return parseStdoutForModeWithOptions(reader, mode, false, true)
}

func parseHistoricalCurrentStdoutForMode(reader io.Reader, mode string) (eventState, error) {
	return parseStdoutForModeWithOptions(reader, mode, false, false)
}

func parseStdoutForModeWithPolicy(reader io.Reader, mode string, strict bool) (eventState, error) {
	return parseStdoutForModeWithOptions(reader, mode, strict, false)
}

// parseStdoutForModeWithOptions consumes every byte supplied by the capture
// reader. Semantic faults stop state growth but never stop reads, preserving
// the core's ability to reach EOF and seal a finite provider invocation. Only
// one bounded line and completion-relevant scalar fields are retained by the
// shared framer and this provider callback.
func parseStdoutForModeWithOptions(reader io.Reader, mode string, strict, nativeHistorical bool) (eventState, error) {
	if mode != clcontract.Mode && mode != clcontract.WorkspaceWriteMode {
		return eventState{mode: mode, strict: strict, nativeHistorical: nativeHistorical, semanticErr: fmt.Errorf("unsupported Claude permission mode %q", mode)}, nil
	}
	state := eventState{mode: mode, strict: strict, nativeHistorical: nativeHistorical}
	semanticErr, readErr := providerjson.ReadJSONL(reader, clcontract.MaxEventLineBytes, func(line []byte) error {
		return processEventLine(&state, line)
	})
	if state.semanticErr == nil && semanticErr != nil {
		state.markSemantic(semanticErr.Error())
	}
	if readErr != nil {
		return state, fmt.Errorf("reading Claude stdout: %w", readErr)
	}
	return state, nil
}

func processEventLine(state *eventState, line []byte) error {
	if state.semanticErr != nil {
		return state.semanticErr
	}
	if !utf8.Valid(line) {
		state.markSemantic("event line is not valid UTF-8")
		return state.semanticErr
	}
	event, err := cllegacy.Decode(line)
	if err != nil {
		state.markSemantic(err.Error())
		return state.semanticErr
	}
	applyEvent(state, event)
	return state.semanticErr
}

func applyEvent(state *eventState, event cllegacy.Event) {
	if state.semanticErr != nil {
		return
	}
	if !bindEventSession(state, event.TypeName, event.Fields) {
		return
	}
	switch event.TypeName {
	case "system":
		applySystemEvent(state, event.Fields)
	case "result":
		applyResultEvent(state, event.Fields)
	case "assistant":
		applyAssistantEvent(state, event.Fields)
	case "user":
		applyUserEvent(state, event.Fields)
	case "error":
		state.markSemantic("top-level error event is terminally ambiguous")
	default:
		if strings.HasPrefix(event.TypeName, "thread.") || strings.HasPrefix(event.TypeName, "turn.") || strings.HasPrefix(event.TypeName, "session.") {
			state.markSemantic("unknown thread/turn/session lifecycle event: " + event.TypeName)
		}
	}
}

func bindEventSession(state *eventState, eventType string, fields map[string]json.RawMessage) bool {
	rawSessionID, exists := fields["session_id"]
	if !exists {
		return true
	}
	sessionID, err := cllegacy.DecodeString(rawSessionID)
	if err != nil || !clcontract.ValidSessionID(sessionID) {
		state.markSemantic(eventType + " session identity is invalid")
		return false
	}
	if state.observedSessionID != "" && sessionID != state.observedSessionID {
		state.markSemantic(eventType + " session identity changed")
		return false
	}
	if state.initSeen && sessionID != state.init.sessionID {
		state.markSemantic(eventType + " session identity conflicts with system/init")
		return false
	}
	state.observedSessionID = sessionID
	return true
}

func applySystemEvent(state *eventState, fields map[string]json.RawMessage) {
	if rawSessionID, exists := fields["session_id"]; exists {
		sessionID, err := cllegacy.DecodeString(rawSessionID)
		if err != nil || !clcontract.ValidSessionID(sessionID) || state.initSeen && sessionID != state.init.sessionID {
			state.markSemantic("system event session identity conflicts with system/init")
			return
		}
	}
	subtype, present, valid := cllegacy.ReadOptionalString(fields, "subtype")
	if !valid {
		state.markSemantic("system subtype is not a string")
		return
	}
	if !present || subtype != "init" {
		if ambiguousSystemSubtype(subtype) {
			state.markSemantic("unknown terminal system lifecycle event: " + subtype)
		}
		return
	}
	applyInitEvent(state, fields)
}

func applyInitEvent(state *eventState, fields map[string]json.RawMessage) {
	if state.initSeen {
		state.markSemantic("multiple system/init events")
		return
	}
	init, err := decodeInitForModeWithOptions(fields, state.mode, state.strict, state.nativeHistorical)
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	state.initSeen = true
	state.init = init
}

func decodeInitForModeWithOptions(fields map[string]json.RawMessage, mode string, strict, nativeHistorical bool) (initState, error) {
	sessionID, version, err := decodeInitIdentity(fields)
	if err != nil {
		return initState{}, err
	}
	permission, apiKeySource, err := decodeInitPolicyForModeWithOptions(fields, mode, strict, nativeHistorical)
	if err != nil {
		return initState{}, err
	}
	cwd, err := decodeInitCWD(fields)
	if err != nil {
		return initState{}, err
	}
	tools, err := allowedToolsForModeWithPolicy(fields, mode, strict)
	if err != nil {
		return initState{}, err
	}
	mcpCount, err := mcpServersWithPolicy(fields, strict)
	if err != nil {
		return initState{}, err
	}
	model, err := decodeInitModel(fields)
	if err != nil {
		return initState{}, err
	}
	return initState{sessionID: sessionID, version: version, cwd: cwd, permission: permission, apiKeySource: apiKeySource, model: model, tools: tools, mcpServerCount: mcpCount}, nil
}

func decodeInitIdentity(fields map[string]json.RawMessage) (string, string, error) {
	sessionID, err := cllegacy.RequiredString(fields, "session_id")
	if err != nil || !clcontract.ValidSessionID(sessionID) {
		return "", "", errors.New("system/init session_id is not a UUID")
	}
	version, err := cllegacy.RequiredString(fields, "claude_code_version")
	if err != nil || !streamfield.ValidText(version) {
		return "", "", errors.New("system/init claude_code_version is invalid")
	}
	return sessionID, version, nil
}

func decodeInitPolicyForModeWithOptions(fields map[string]json.RawMessage, mode string, strict, nativeHistorical bool) (string, string, error) {
	permission, err := cllegacy.RequiredString(fields, "permissionMode")
	var wantPermission string
	switch mode {
	case clcontract.Mode:
		wantPermission = "plan"
		if strict || nativeHistorical {
			wantPermission = "dontAsk"
		}
	case clcontract.WorkspaceWriteMode:
		wantPermission = "bypassPermissions"
		if strict || nativeHistorical {
			wantPermission = "acceptEdits"
		}
	default:
		return "", "", fmt.Errorf("unsupported Claude permission mode %q", mode)
	}
	if err != nil || permission != wantPermission {
		return "", "", fmt.Errorf("system/init permissionMode is not %s", wantPermission)
	}
	if strict {
		apiKeySource, policyErr := cllegacy.RequiredString(fields, "apiKeySource")
		if policyErr != nil || apiKeySource != "none" {
			return "", "", errors.New("system/init apiKeySource is not none")
		}
		return permission, apiKeySource, nil
	}
	apiKeySource, err := cllegacy.RequiredString(fields, "apiKeySource")
	if err != nil || !streamfield.ValidText(apiKeySource) {
		return "", "", errors.New("system/init apiKeySource is invalid")
	}
	return permission, apiKeySource, nil
}

func decodeInitCWD(fields map[string]json.RawMessage) (string, error) {
	cwd, err := cllegacy.RequiredString(fields, "cwd")
	if err != nil || !streamfield.ValidText(cwd) {
		return "", errors.New("system/init cwd is invalid")
	}
	return cwd, nil
}

func decodeInitModel(fields map[string]json.RawMessage) (string, error) {
	rawModel, exists := fields["model"]
	if !exists {
		return "", nil
	}
	model, err := cllegacy.DecodeString(rawModel)
	if err != nil || !streamfield.ValidModelName(model) {
		return "", errors.New("system/init model is invalid")
	}
	return model, nil
}

func allowedToolsForModeWithPolicy(fields map[string]json.RawMessage, mode string, strict bool) ([]string, error) {
	tools, err := decodeToolList(fields)
	if err != nil {
		return nil, err
	}
	if !strict {
		return validateNativeToolList(tools)
	}
	return validateLegacyToolList(tools, mode)
}

func decodeToolList(fields map[string]json.RawMessage) ([]string, error) {
	raw, ok := fields["tools"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, errors.New("system/init tools are missing")
	}
	var tools []string
	if err := json.Unmarshal(raw, &tools); err != nil || tools == nil {
		return nil, errors.New("system/init tools are not an array of strings")
	}
	return tools, nil
}

func validateNativeToolList(tools []string) ([]string, error) {
	seen := make(map[string]struct{}, len(tools))
	for _, tool := range tools {
		if !streamfield.ValidText(tool) {
			return nil, errors.New("system/init tool name is invalid")
		}
		if _, exists := seen[tool]; exists {
			return nil, fmt.Errorf("system/init tool %q is duplicated", tool)
		}
		seen[tool] = struct{}{}
	}
	return tools, nil
}

func validateLegacyToolList(tools []string, mode string) ([]string, error) {
	seen := make(map[string]struct{}, len(tools))
	required := map[string]bool{"Read": false, "Glob": false, "Grep": false}
	if mode == clcontract.WorkspaceWriteMode {
		required["Edit"] = false
		required["Write"] = false
	}
	for _, tool := range tools {
		if !streamfield.ValidText(tool) {
			return nil, errors.New("system/init tool name is invalid")
		}
		if _, exists := seen[tool]; exists {
			return nil, fmt.Errorf("system/init tool %q is duplicated", tool)
		}
		seen[tool] = struct{}{}
		if _, okay := required[tool]; !okay && tool != "EndConversation" {
			return nil, fmt.Errorf("system/init exposes unsupported tool %q", tool)
		}
		required[tool] = true
	}
	for tool, found := range required {
		if !found {
			return nil, fmt.Errorf("system/init is missing required tool %q", tool)
		}
	}
	return tools, nil
}

func mcpServersWithPolicy(fields map[string]json.RawMessage, strict bool) (int, error) {
	raw, ok := fields["mcp_servers"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return 0, errors.New("system/init mcp_servers are missing")
	}
	var servers []json.RawMessage
	if err := json.Unmarshal(raw, &servers); err != nil || servers == nil {
		return 0, errors.New("system/init mcp_servers are not an array")
	}
	if strict && len(servers) != 0 {
		return len(servers), errors.New("system/init exposes MCP servers")
	}
	return len(servers), nil
}

func applyAssistantEvent(state *eventState, fields map[string]json.RawMessage) {
	if state.resultSeen {
		state.markSemantic("assistant event follows result")
		return
	}
	if !state.initSeen {
		state.markSemantic("assistant event precedes system/init")
		return
	}
	if err := clmessage.ValidateLegacy(fields, "assistant", state.mode, state.strict); err != nil {
		state.markSemantic(err.Error())
	}
}

func applyUserEvent(state *eventState, fields map[string]json.RawMessage) {
	if state.resultSeen {
		state.markSemantic("user event follows result")
		return
	}
	if !state.initSeen {
		state.markSemantic("user event precedes system/init")
		return
	}
	if err := clmessage.ValidateLegacy(fields, "user", state.mode, state.strict); err != nil {
		state.markSemantic(err.Error())
	}
}

func ambiguousSystemSubtype(subtype string) bool {
	if subtype == "" {
		return false
	}
	lower := strings.ToLower(subtype)
	for _, marker := range []string{"abort", "cancel", "error", "fail", "interrupt", "shutdown", "stop", "timeout", "timed_out", "timed-out", "refusal"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
