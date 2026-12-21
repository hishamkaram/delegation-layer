package stream

import (
	"errors"
	"fmt"
	"io"
	"strings"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clwire "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/wire"
	clmessage "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/internal/message"
	clresult "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/internal/result"
	clpolicyversion "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/policy"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

func parseStdout(reader io.Reader) (eventState, error) {
	return parseCurrentClaudeStdoutForMode(reader, clcontract.Mode, clpolicyversion.Scoped)
}

func parseStdoutForMode(reader io.Reader, mode string, policy clpolicyversion.Completion) (eventState, error) {
	return parseCurrentClaudeStdoutForMode(reader, mode, policy)
}

func parseCurrentClaudeStdoutForMode(reader io.Reader, mode string, policy clpolicyversion.Completion) (eventState, error) {
	state := eventState{mode: mode, current: true, attribution: newCompletionAttribution(policy)}
	if mode != clcontract.Mode && mode != clcontract.WorkspaceWriteMode {
		state.semanticErr = fmt.Errorf("unsupported Claude permission mode %q", mode)
		return state, nil
	}
	semanticErr, readErr := providerjson.ReadRecords(reader, func(value providerjson.Value, _ uint64) error {
		if state.semanticErr != nil {
			return state.semanticErr
		}
		if value.Start == value.End {
			state.markSemantic("blank JSONL event line")
			return state.semanticErr
		}
		return processClaudeCurrentRecord(&state, value)
	})
	if state.semanticErr == nil && semanticErr != nil {
		state.markSemantic(semanticErr.Error())
	}
	if readErr != nil {
		return state, fmt.Errorf("reading Claude stdout: %w", readErr)
	}
	state.attribution.finish(&state)
	return state, nil
}

func processClaudeCurrentRecord(state *eventState, value providerjson.Value) error {
	if state.attribution != nil {
		state.attribution.selected = nil
	}
	event, err := state.attribution.decodeEvent(value)
	if err != nil {
		state.markSemantic(err.Error())
		return state.semanticErr
	}
	applyClaudeCompletionEvent(state, event)
	return state.semanticErr
}

func bindClaudeCurrentSession(state *eventState, event clwire.Event) bool {
	value, ok := event.Fields["session_id"]
	if !ok {
		return true
	}
	sessionID, err := value.String(128)
	if err != nil || !clcontract.ValidSessionID(sessionID) {
		state.markSemantic(event.TypeName + " session identity is invalid")
		return false
	}
	if state.observedSessionID != "" && state.observedSessionID != sessionID {
		state.markSemantic(event.TypeName + " session identity changed")
		return false
	}
	if state.initSeen && state.init.sessionID != sessionID {
		state.markSemantic(event.TypeName + " session identity conflicts with system/init")
		return false
	}
	state.observedSessionID = sessionID
	return true
}

func applyClaudeCurrentEvent(state *eventState, event clwire.Event) {
	if state.semanticErr != nil || !bindClaudeCurrentSession(state, event) {
		return
	}
	switch event.TypeName {
	case "system":
		applyClaudeCurrentSystem(state, event.Fields)
	case "result":
		applyClaudeCurrentResult(state, event.Fields, event.Value)
	case "assistant":
		applyClaudeCurrentMessageEvent(state, event.Fields, "assistant")
	case "user":
		applyClaudeCurrentMessageEvent(state, event.Fields, "user")
	case "error":
		state.markSemantic("top-level error event is terminally ambiguous")
	case "rate_limit_event":
		state.attribution.observeRateLimit(state, event)
	default:
		if strings.HasPrefix(event.TypeName, "thread.") || strings.HasPrefix(event.TypeName, "turn.") || strings.HasPrefix(event.TypeName, "session.") {
			state.markSemantic("unknown thread/turn/session lifecycle event: " + event.TypeName)
		}
	}
}

func applyClaudeCurrentSystem(state *eventState, fields map[string]providerjson.Value) {
	subtype, present, err := streamfield.OptionalString(fields, "subtype", 256)
	if err != nil {
		state.markSemantic("system subtype is not a string")
		return
	}
	if !present || subtype != "init" {
		if ambiguousSystemSubtype(subtype) {
			state.markSemantic("unknown terminal system lifecycle event: " + subtype)
		}
		return
	}
	if state.resultSeen {
		state.markSemantic("system/init follows result")
		return
	}
	if state.initSeen {
		state.markSemantic("multiple system/init events")
		return
	}
	init, err := state.attribution.decodeInit(fields, state.mode)
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	state.initSeen = true
	state.init = init
	state.observedSessionID = init.sessionID
}

// decodeClaudeCurrentInit is the frozen strict init decoder: every listed
// field is required or validated and compared on a repeated init.
func decodeClaudeCurrentInit(fields map[string]providerjson.Value, mode string) (initState, error) {
	sessionID, err := decodeClaudeInitSession(fields)
	if err != nil {
		return initState{}, err
	}
	version, err := streamfield.RequiredText(fields, "claude_code_version", 256)
	if err != nil {
		return initState{}, errors.New("system/init claude_code_version is invalid")
	}
	permission, err := decodeClaudeInitPermission(fields, mode)
	if err != nil {
		return initState{}, err
	}
	apiKeySource, err := streamfield.RequiredText(fields, "apiKeySource", 256)
	if err != nil {
		return initState{}, errors.New("system/init apiKeySource is invalid")
	}
	cwd, err := streamfield.RequiredText(fields, "cwd", 4096)
	if err != nil {
		return initState{}, errors.New("system/init cwd is invalid")
	}
	tools, err := decodeClaudeCurrentTools(fields)
	if err != nil {
		return initState{}, err
	}
	mcpCount, err := decodeClaudeCurrentMCPServers(fields)
	if err != nil {
		return initState{}, err
	}
	model := ""
	if rawModel, present, modelErr := streamfield.OptionalString(fields, "model", streamfield.MaxModelNameBytes); modelErr != nil {
		return initState{}, errors.New("system/init model is invalid")
	} else if present {
		if !streamfield.ValidModelName(rawModel) {
			return initState{}, errors.New("system/init model is invalid")
		}
		model = rawModel
	}
	return initState{sessionID: sessionID, version: version, cwd: cwd, permission: permission, apiKeySource: apiKeySource, model: model, tools: tools, mcpServerCount: mcpCount}, nil
}

func decodeClaudeCurrentTools(fields map[string]providerjson.Value) ([]string, error) {
	value, ok := fields["tools"]
	if !ok || providerjson.IsBoundedNull(value) {
		return nil, errors.New("system/init tools are missing")
	}
	tools := make([]string, 0)
	seen := make(map[string]struct{})
	err := value.Array(func(element providerjson.Value) error {
		if len(tools) >= clcontract.MaxCurrentToolCount {
			return errors.New("system/init tools exceed bounded inventory")
		}
		tool, err := element.String(streamfield.MaxModelNameBytes)
		if err != nil || !streamfield.ValidText(tool) {
			return errors.New("system/init tool name is invalid")
		}
		if _, exists := seen[tool]; exists {
			return fmt.Errorf("system/init tool %q is duplicated", tool)
		}
		seen[tool] = struct{}{}
		tools = append(tools, tool)
		return nil
	})
	if err != nil {
		return nil, errors.New("system/init tools are not an array of strings")
	}
	return tools, nil
}

func decodeClaudeCurrentMCPServers(fields map[string]providerjson.Value) (int, error) {
	value, ok := fields["mcp_servers"]
	if !ok || providerjson.IsBoundedNull(value) {
		return 0, errors.New("system/init mcp_servers are missing")
	}
	count := 0
	if err := value.Array(func(element providerjson.Value) error {
		count++
		return element.Validate()
	}); err != nil {
		return 0, errors.New("system/init mcp_servers are not an array")
	}
	return count, nil
}

func applyClaudeCurrentMessageEvent(state *eventState, fields map[string]providerjson.Value, eventType string) {
	if state.resultSeen {
		state.markSemantic(eventType + " event follows result")
		return
	}
	if !state.initSeen {
		state.markSemantic(eventType + " event precedes system/init")
		return
	}
	if err := clmessage.Validate(fields, eventType, state.attribution.advisoryWire()); err != nil {
		state.markSemantic(err.Error())
	}
}

// validateClaudeCurrentMessageEvent validates known content blocks. advisory
// is the immutable policy's choice to accept an unknown content block type as
// opaque JSON instead of rejecting it.
func applyClaudeCurrentResult(state *eventState, fields map[string]providerjson.Value, value providerjson.Value) {
	if state.resultSeen {
		state.markSemantic("multiple result events")
		return
	}
	if !state.initSeen {
		state.markSemantic("result precedes system/init")
		return
	}
	result, err := clresult.Current(fields, state.init.sessionID, value, state.attribution.classifiesFailedRequests())
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	state.resultSeen = true
	state.result = result
}
