package acp

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/stdoutline"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
)

// acpStopCancelled is the stop reason OpenCode reports after a client refuses
// a permission: the refusal ends the turn instead of returning to the model.
const acpStopCancelled = "cancelled"

// acpRefusedPermissions is what read-only mode refused in one turn. Actions
// come from the fixed vocabulary of acpRefusedAction, each kept once in request
// order, so the state is bounded however many requests a turn makes. first is
// the record of the first refused request and last that of the latest one.
type acpRefusedPermissions struct {
	actions []string
	first   stdoutline.Location
	last    stdoutline.Location
}

func (r *acpRefusedPermissions) add(toolKind string, at stdoutline.Location) {
	if len(r.actions) == 0 {
		r.first = at
	}
	r.last = at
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
			"The first request is on line %d of the task's raw stdout. To let tasks continue without an action, add a deny rule that covers it to OpenCode's permissions.", actions, r.first.Line),
		Event:  r.first.Line,
		Offset: r.first.Offset,
	}
}

// acpTurnDiagnostic explains a rejected turn. The refused permissions, or a
// question of an interactive task, explain it only when they are the one
// recorded cause: OpenCode cancelled the turn and exited normally, and the seal
// carries no error beyond that same cancellation. When both happened, the later
// one is named.
func acpTurnDiagnostic(refusal string, seal exitrecord.ProviderExitRecord, session *acpSession) outputdiagnostic.OutputDiagnostic {
	if diagnostic, ours := exectransport.RecordFaultDiagnostic(seal.Error); ours {
		return diagnostic
	}
	completion := session.completion()
	fault := exectransport.ProtocolFault
	var asked stdoutline.Location
	if session.user != nil {
		fault, asked = exectransport.InteractionFault, session.user.asked.Last()
	}
	if session.stopReason != acpStopCancelled || !errors.Is(completion, errACPTurnFailed) ||
		seal.ExitCode != 0 || (seal.Error != "" && seal.Error != fault(completion)) {
		return acpDiagnostic(refusal)
	}
	switch {
	case asked.Line > session.refused.last.Line:
		return session.user.asked.Ending()
	case len(session.refused.actions) > 0:
		return session.refused.diagnostic()
	default:
		return acpDiagnostic(refusal)
	}
}
