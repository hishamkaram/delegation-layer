package acp

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
)

// acpStopCancelled is the stop reason OpenCode reports after a client refuses
// a permission: the refusal ends the turn instead of returning to the model.
const acpStopCancelled = "cancelled"

// acpRecord locates one stdout record: its one-based line and the zero-based
// byte offset of its first byte.
type acpRecord struct {
	line   uint64
	offset int64
}

// acpRefusedPermissions is what read-only mode refused in one turn. Actions
// come from the fixed vocabulary of acpRefusedAction, each kept once in request
// order, so the state is bounded however many requests a turn makes. first is
// the record of the first refused request.
type acpRefusedPermissions struct {
	actions []string
	first   acpRecord
}

func (r *acpRefusedPermissions) add(toolKind string, at acpRecord) {
	if len(r.actions) == 0 {
		r.first = at
	}
	if action := acpRefusedAction(toolKind); !slices.Contains(r.actions, action) {
		r.actions = append(r.actions, action)
	}
}

// acpRefusedAction describes a native tool kind in Delegate's own words. A
// kind that names no specific action, or is not known, is a tool use.
func acpRefusedAction(toolKind string) string {
	switch toolKind {
	case "read":
		return "read a file"
	case "edit":
		return "edit a file"
	case "delete":
		return "delete a file"
	case "move":
		return "move a file"
	case "search":
		return "search files"
	case "execute":
		return "run a command"
	case "fetch":
		return "fetch from the network"
	default:
		return "use a tool"
	}
}

// diagnostic reports what was refused before the turn ended. It states the
// order of events, not that a particular refusal ended the turn, and copies no
// provider text: the record location leads to the request.
func (r *acpRefusedPermissions) diagnostic() outputdiagnostic.OutputDiagnostic {
	last := len(r.actions) - 1
	actions := r.actions[last]
	if last > 0 {
		actions = strings.Join(r.actions[:last], ", ") + " and " + actions
	}
	return outputdiagnostic.OutputDiagnostic{
		Code: "permission_refused",
		Message: fmt.Sprintf("OpenCode asked for permission to %s. Read-only tasks refuse permission requests, and OpenCode then ended the turn. "+
			"The first request is on line %d of the task's raw stdout. To let tasks continue without an action, add a deny rule that covers it to OpenCode's permissions.", actions, r.first.line),
		Event:  r.first.line,
		Offset: r.first.offset,
	}
}

// acpTurnDiagnostic explains a rejected turn. The refused permissions explain
// it only when they are the one recorded cause: OpenCode cancelled the turn and
// exited normally, and the seal carries no error beyond that same cancellation.
func acpTurnDiagnostic(refusal string, seal exitrecord.ProviderExitRecord, session *acpSession) outputdiagnostic.OutputDiagnostic {
	completion := session.completion()
	if len(session.refused.actions) == 0 || session.stopReason != acpStopCancelled || !errors.Is(completion, errACPTurnFailed) ||
		seal.ExitCode != 0 || (seal.Error != "" && seal.Error != exectransport.ProtocolFault(completion)) {
		return acpDiagnostic(refusal)
	}
	return session.refused.diagnostic()
}
