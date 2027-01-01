package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation"
)

const (
	// ProtocolVersion is the only ACP major version the adapter negotiates.
	ProtocolVersion = 1
	// MaxFrameBytes keeps every outbound line, plus its newline, within the
	// 32 MiB default incoming-message limit of the ACP SDK ndJsonStream. The
	// prompt frame is the only frame that can approach it.
	MaxFrameBytes = 32*1024*1024 - 1
	ClientName    = "delegation-layer"
	ClientVersion = "1"

	MethodInitialize      = "initialize"
	MethodSessionNew      = "session/new"
	MethodSessionResume   = "session/resume"
	MethodSetConfigOption = "session/set_config_option"
	MethodSessionPrompt   = "session/prompt"
	MethodSessionUpdate   = "session/update"
	MethodPermission      = "session/request_permission"

	ConfigMode  = "mode"
	ConfigModel = "model"

	// CodeMethodNotFound answers a request this client does not support.
	CodeMethodNotFound = -32601

	AllowOnce  = "allow_once"
	RejectOnce = "reject_once"
)

// ErrFrameTooLarge reports an outbound frame the native reader would
// refuse. It is raised before the first native request.
var ErrFrameTooLarge = errors.New("encoded ACP frame exceeds the native message limit")

// RequestKey is the ID of an outbound request. Integers count the setup
// requests; a string names a prompt, so its answer tells which one it settles.
type RequestKey interface{ int64 | string }

type acpRequestFrame[K RequestKey, P any] struct {
	JSONRPC string `json:"jsonrpc"`
	ID      K      `json:"id"`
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

// TextPrompt returns the content of a prompt with one text block for each text.
// HTML escaping is disabled for the reason encodeACPFrame gives.
func TextPrompt(texts ...string) (json.RawMessage, error) {
	blocks := make([]acpTextBlock, len(texts))
	for index, text := range texts {
		blocks[index] = acpTextBlock{Type: "text", Text: text}
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(blocks); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'}), nil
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

func EncodeRequest[K RequestKey, P any](id K, method string, params P) ([]byte, error) {
	return encodeACPFrame(acpRequestFrame[K, P]{JSONRPC: "2.0", ID: id, Method: method, Params: params})
}

func EncodePermissionReply(id json.RawMessage, outcome PermissionOutcome) ([]byte, error) {
	return encodeACPFrame(acpResultFrame[acpPermissionResult]{JSONRPC: "2.0", ID: id, Result: acpPermissionResult{Outcome: outcome}})
}

// EncodeQuestionReply returns the response to a question.
func EncodeQuestionReply(id json.RawMessage, reply elicitation.Reply) ([]byte, error) {
	return encodeACPFrame(acpResultFrame[elicitation.Reply]{JSONRPC: "2.0", ID: id, Result: reply})
}

// EncodeError refuses a native request.
func EncodeError(id json.RawMessage, code int, message string) ([]byte, error) {
	return encodeACPFrame(acpErrorFrame{JSONRPC: "2.0", ID: id, Error: acpRPCError{Code: code, Message: message}})
}
