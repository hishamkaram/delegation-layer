package presentation

import (
	"errors"
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsehuman"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorguidance"
)

// Outcome is a by-value projection. Rendering cannot change the invocation's
// retained envelope or the caller's disclosure policy.
type Outcome struct {
	Response        controlresponse.Envelope
	Code            int
	Err             error
	ConnectorOutput connectorview.Policy
}

func Write(parsed commandinput.Values, result Outcome, stdout, stderr io.Writer) int {
	result.Response.Connector = result.Response.Connector.WithWorkspace(parsed.Connector.IncludeWorkspaceConstraint || parsed.Connector.Workspace() != nil)
	if original := result.Response.SupervisorControl; original != nil {
		control := *original
		control.Guidance = supervisorguidance.Explain(control)
		result.Response.SupervisorControl = &control
	}
	if parsed.JSON {
		if err := responsejson.WriteWithPolicy(stdout, parsed.Command, &result.Response, result.Err, responsejson.SelectPolicy(parsed, result.Response, result.ConnectorOutput)); err != nil {
			return commandOutputFailure(stderr, result.Response, err)
		}
	} else {
		if err := responsehuman.Write(stdout, result.Response); err != nil {
			return commandOutputFailure(stderr, result.Response, err)
		}
		if result.Err != nil {
			return commandoutput.CLIError(stderr, dispatchfailure.PresentationError(parsed.Command, result.Response.TaskRecord, result.Err), result.Code)
		}
	}
	return result.Code
}

func commandOutputFailure(stderr io.Writer, response controlresponse.Envelope, err error) int {
	if response.Command == "schedule" && response.Schedule != nil && response.Schedule.ID != "" {
		return commandoutput.CLIError(stderr, fmt.Errorf("writing schedule output for %s: %w; inspect with schedule show %s", response.Schedule.ID, err, response.Schedule.ID), 1)
	}
	if errors.Is(err, commandoutput.ErrJSONResponseTooLarge) {
		return commandoutput.CLIError(stderr, commandoutput.ErrJSONResponseTooLarge, 1)
	}
	return 1
}
