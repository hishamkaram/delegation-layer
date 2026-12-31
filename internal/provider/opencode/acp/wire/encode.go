package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

const (
	// ProtocolVersion is the only ACP major version the adapter negotiates.
	ProtocolVersion = 1
	// MaxFrameBytes keeps every outbound line, plus its newline, within the
	// 32 MiB default incoming-message limit of the ACP SDK ndJsonStream that
	// OpenCode uses. The prompt frame is the only frame that can approach it.
	MaxFrameBytes = 32*1024*1024 - 1
	// BriefHeader is a visible text block sent before the exact brief.
	// OpenCode joins visible prompt text and runs a native command when the
	// trimmed result starts with "/name"; this header never does, so a brief
	// such as "/compact" is delivered as literal task text. The brief itself
	// is never modified or restricted.
	BriefHeader   = "Delegated task brief. The next text block is the exact task supplied by the requester."
	ClientName    = "delegation-layer"
	ClientVersion = "1"

	MethodInitialize      = "initialize"
	MethodSessionNew      = "session/new"
	MethodSessionResume   = "session/resume"
	MethodSetConfigOption = "session/set_config_option"
	MethodSessionPrompt   = "session/prompt"
	MethodSessionUpdate   = "session/update"
	MethodPermission      = "session/request_permission"
	acpCodeMethodNotFound = -32601

	ConfigMode   = "mode"
	ConfigModel  = "model"
	ConfigEffort = "effort"

	AllowOnce  = "allow_once"
	RejectOnce = "reject_once"

	// WorstRequestID exceeds every request ID the adapter sends. With the
	// longest accepted session ID it bounds the prompt frame before any
	// native request is sent.
	WorstRequestID = int64(1) << 62
)

var (
	// ErrFrameTooLarge reports an outbound frame the native reader would
	// refuse. It is raised before the first native request.
	ErrFrameTooLarge = errors.New("encoded OpenCode ACP frame exceeds the native message limit")
	// ErrBrief reports a brief that cannot be carried as ACP text.
	ErrBrief = errors.New("OpenCode ACP text content requires a nonempty UTF-8 brief within the brief size limit")
)

type acpRequestFrame[P any] struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  P      `json:"params"`
}

type acpResultFrame[R any] struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  R               `json:"result"`
}

type acpErrorFrame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   acpRPCError     `json:"error"`
}

type acpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// InitializeParams advertises no client filesystem, terminal, authentication or
// child-session capability. Only an interactive task advertises form questions.
type InitializeParams struct {
	ProtocolVersion    int                   `json:"protocolVersion"`
	ClientCapabilities acpClientCapabilities `json:"clientCapabilities"`
	ClientInfo         Implementation        `json:"clientInfo"`
}

type acpClientCapabilities struct {
	FS        acpFileSystemCapability `json:"fs"`
	Terminal  bool                    `json:"terminal"`
	Questions *elicitation.Capability `json:"elicitation,omitempty"`
}

// NewInitializeParams returns the params of the first request.
func NewInitializeParams(questions bool) InitializeParams {
	params := InitializeParams{ProtocolVersion: ProtocolVersion, ClientInfo: Implementation{Name: ClientName, Version: ClientVersion}}
	if questions {
		params.ClientCapabilities.Questions = &elicitation.Capability{}
	}
	return params
}

type acpFileSystemCapability struct {
	ReadTextFile  bool `json:"readTextFile"`
	WriteTextFile bool `json:"writeTextFile"`
}

type Implementation struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// acpNoMCPServers always encodes as an empty JSON array: the adapter adds no
// MCP server to the native session.
type acpNoMCPServers struct{}

func (acpNoMCPServers) MarshalJSON() ([]byte, error) { return []byte("[]"), nil }

type NewSessionParams struct {
	Cwd        string          `json:"cwd"`
	MCPServers acpNoMCPServers `json:"mcpServers"`
}

type ResumeSessionParams struct {
	SessionID  string          `json:"sessionId"`
	Cwd        string          `json:"cwd"`
	MCPServers acpNoMCPServers `json:"mcpServers"`
}

type SetConfigOptionParams struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     string `json:"value"`
}

type PromptParams struct {
	SessionID string          `json:"sessionId"`
	Prompt    json.RawMessage `json:"prompt"`
}

type acpTextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type acpPermissionResult struct {
	Outcome PermissionOutcome `json:"outcome"`
}

type PermissionOutcome struct {
	Outcome  string `json:"outcome"`
	OptionID string `json:"optionId,omitempty"`
}

// encodeACPFrame returns one compact JSON line without its newline. HTML
// escaping is disabled so the size reflects the exact text, and every frame
// is checked against the native limit before the core may write it.
func encodeACPFrame[T any](frame T) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(frame); err != nil {
		return nil, err
	}
	data := bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'})
	if len(data) > MaxFrameBytes {
		return nil, fmt.Errorf("%w: %d bytes exceeds %d", ErrFrameTooLarge, len(data), MaxFrameBytes)
	}
	return data, nil
}

func EncodeRequest[P any](id int64, method string, params P) ([]byte, error) {
	return encodeACPFrame(acpRequestFrame[P]{JSONRPC: "2.0", ID: id, Method: method, Params: params})
}

// EncodePrompt validates the brief and returns the exact ACP prompt array:
// the fixed header text block followed by the unmodified brief. It proves that
// the prompt frame fits the native limit with the longest accepted session
// identifier and request ID, so an unencodable brief fails before initialize.
func EncodePrompt(brief []byte) (json.RawMessage, error) {
	if len(brief) == 0 || len(brief) > task.MaxBriefSize || !utf8.Valid(brief) {
		return nil, ErrBrief
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode([]acpTextBlock{{Type: "text", Text: BriefHeader}, {Type: "text", Text: string(brief)}}); err != nil {
		return nil, err
	}
	content := json.RawMessage(bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'}))
	worst := PromptParams{SessionID: strings.Repeat("s", MaxSessionIDBytes), Prompt: content}
	if _, err := EncodeRequest(WorstRequestID, MethodSessionPrompt, worst); err != nil {
		return nil, err
	}
	return content, nil
}

func EncodePermissionReply(id json.RawMessage, outcome PermissionOutcome) ([]byte, error) {
	return encodeACPFrame(acpResultFrame[acpPermissionResult]{JSONRPC: "2.0", ID: id, Result: acpPermissionResult{Outcome: outcome}})
}

func EncodeMethodNotFound(id json.RawMessage) ([]byte, error) {
	return encodeError(id, acpCodeMethodNotFound, "method not supported by the Delegate OpenCode ACP client")
}
