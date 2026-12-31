// Package settings decides whether a Codex thread runs with the settings the
// task requested.
package settings

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	cxargs "github.com/hishamkaram/delegation-layer/internal/provider/codex/arguments"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxoutcome "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/outcome"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Reported holds what Codex says a thread uses. A missing or unreadable value
// is empty and confirms nothing.
type Reported struct {
	Model   string
	Effort  string
	Sandbox string
}

// Read returns what a thread response says the thread uses. A
// missing or unreadable setting is left empty.
func Read(result providerjson.Value) Reported {
	return Reported{
		Model:   reportedText(result, "model"),
		Effort:  reportedText(result, "reasoningEffort"),
		Sandbox: reportedSandbox(result),
	}
}

func reportedText(result providerjson.Value, name string) string {
	fields, err := result.Object(name)
	if err != nil {
		return ""
	}
	text, err := streamfield.RequiredString(fields, name, controlrecord.MaxControlRecordSize)
	if err != nil {
		return ""
	}
	return text
}

// reportedSandbox returns the sandbox type in a thread response. A missing or
// unreadable report confirms no sandbox and returns the empty string.
func reportedSandbox(result providerjson.Value) string {
	fields, err := result.Object("sandbox")
	if err != nil {
		return ""
	}
	sandbox, ok := fields["sandbox"]
	if !ok {
		return ""
	}
	fields, err = sandbox.Object("type")
	if err != nil {
		return ""
	}
	sandboxType, err := streamfield.RequiredString(fields, "type", streamfield.MaxItemTypeBytes)
	if err != nil {
		return ""
	}
	return sandboxType
}

var sandboxTypes = map[string]string{
	cxcontract.Mode:               "readOnly",
	cxcontract.WorkspaceWriteMode: "workspaceWrite",
	cxcontract.UnrestrictedMode:   "dangerFullAccess",
}

// ConfirmFullAccess checks only a task that requested full access.
func ConfirmFullAccess(request taskspec.TaskRecord, reported Reported) error {
	if request.Mode == cxcontract.UnrestrictedMode && reported.Sandbox != sandboxTypes[request.Mode] {
		return cxoutcome.ErrFullAccessUnconfirmed
	}
	return nil
}

// Confirm checks the sandbox, and the model and effort when the task named
// them. It proves what Codex will use, not that the service offers it.
func Confirm(request taskspec.TaskRecord, reported Reported) error {
	if err := ConfirmFullAccess(request, reported); err != nil {
		return err
	}
	if expected, known := sandboxTypes[request.Mode]; !known || reported.Sandbox != expected {
		return cxoutcome.ErrSandboxUnconfirmed
	}
	if model := request.RequestedConfig.Model; model != "" && reported.Model != model {
		return cxoutcome.ErrModelUnconfirmed
	}
	if effort := cxargs.NativeEffort(request.RequestedConfig.Effort); effort != "" && reported.Effort != effort {
		return cxoutcome.ErrEffortUnconfirmed
	}
	return nil
}
