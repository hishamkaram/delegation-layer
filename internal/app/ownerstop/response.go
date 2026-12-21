package ownerstop

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
)

// Response describes only the selected infrastructure owner.
// Its serving release does not report Pueue or task termination.
type Response struct {
	Action string `json:"action"`
	ownerstatus.OwnerStopResult
}

func WriteHuman(output *strings.Builder, owner *Response) {
	if owner == nil {
		return
	}
	fmt.Fprintf(output, "supervisor_owner action=%s state=%s process_closure=%s", owner.Action, owner.State, owner.ProcessClosure)
	if owner.Startup.Sequence != 0 {
		fmt.Fprintf(output, " startup_sequence=%d startup_epoch=%s", owner.Startup.Sequence, owner.Startup.Epoch)
	}
	output.WriteByte('\n')
}
