package guiresult

import (
	"encoding/json"
	"errors"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
)

func Finish(profile string, result guiupgrade.Result, response gatewayreply.Response, err error) (bool, gatewayreply.Response, error) {
	if len(result.Response) == 0 {
		if err == nil {
			err = guiupgrade.ErrRecord
		}
		if errors.Is(err, guiupgrade.ErrUnknown) && response.Upgrade != nil {
			response.Upgrade.Phase = "gui_invocation_observation"
		}
		return true, response, err
	}
	return Decode(profile, result, response, err)
}

func Decode(profile string, result guiupgrade.Result, response gatewayreply.Response, err error) (bool, gatewayreply.Response, error) {
	var reply gatewayreply.Response
	if decodeErr := json.Unmarshal(result.Response, &reply); decodeErr != nil || reply.SchemaVersion != 1 || reply.Command != "gateway" || reply.Action != "upgrade" || reply.Profile != profile {
		return true, response, errors.Join(err, guiupgrade.ErrRecord, decodeErr)
	}
	if validation := result.ValidateResponseMetadata(); validation != nil {
		return true, response, errors.Join(err, validation)
	}
	if result.ExitCode < 0 || result.ExitCode > 255 {
		return true, reply, errors.Join(err, guiupgrade.ErrRecord)
	}
	if err != nil {
		return true, reply, err
	}
	reply.GUIExitCode = &result.ExitCode
	return true, reply, nil
}
