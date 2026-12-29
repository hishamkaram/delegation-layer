package responsejson

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	diagnostictext "github.com/hishamkaram/delegation-layer/internal/app/diagnostic"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	"github.com/hishamkaram/delegation-layer/internal/app/resourceview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
)

func WriteResponse(stdout io.Writer, command string, response *controlresponse.Envelope, resultErr error) error {
	return WriteWithPolicy(stdout, command, response, resultErr, Policy{Limit: OrdinaryLimit(*response)})
}

func WriteWithPolicy(stdout io.Writer, command string, response *controlresponse.Envelope, resultErr error, policy Policy) error {
	if policy.Connector == connectorview.Binding {
		copy := *response
		response = &copy
	}
	response.SetError(resultErr)
	if (command == "dispatch" || command == "continue") && resultErr != nil {
		if response.Failure == nil {
			failure := dispatchfailure.Classify(resultErr, response.TaskRecord)
			response.Failure = &failure
		}
		failure := response.Failure
		response.Error = failureview.Message(failure.Code)
		if public := dispatchfailure.PublicError(*failure, resultErr); public != nil {
			response.Error = public.Error()
		}
	}
	return WriteWithLimit(stdout, ProjectConnectorOutput(*response, policy.Connector), policy.Limit)
}

func Write(w io.Writer, response controlresponse.Envelope) error {
	return WriteWithLimit(w, response, OrdinaryLimit(response))
}

func WriteWithLimit(w io.Writer, response controlresponse.Envelope, limit int) error {
	data, err := Encode(response)
	if err != nil {
		return err
	}
	if len(data) > limit && response.ContinuedBy != nil {
		// A side observation must not cost the caller the result or its errors.
		response.ContinuedBy = nil
		return WriteWithLimit(w, response, limit)
	}
	if len(data) > limit {
		for budget := 4096; budget >= 0; budget /= 2 {
			candidate := truncateDiagnostics(response, budget)
			data, err = Encode(candidate)
			if err != nil {
				return err
			}
			if len(data) <= limit {
				break
			}
			if budget == 0 {
				return commandoutput.ErrJSONResponseTooLarge
			}
		}
	}
	if len(data) > limit {
		return commandoutput.ErrJSONResponseTooLarge
	}
	return commandoutput.WriteAll(w, data)
}

func Encode(response controlresponse.Envelope) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(response); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func truncateDiagnostics(response controlresponse.Envelope, budget int) controlresponse.Envelope {
	candidate := response
	var truncated bool
	candidate.Error, truncated = diagnostictext.Truncate(response.Error, budget)
	candidate.ErrorTruncated = response.ErrorTruncated || truncated
	if response.Stops != nil {
		candidate.Stops = append([]controlresponse.Stop(nil), response.Stops...)
		for i := range candidate.Stops {
			candidate.Stops[i].Message, truncated = diagnostictext.Truncate(response.Stops[i].Message, budget)
			candidate.Stops[i].MessageTruncated = response.Stops[i].MessageTruncated || truncated
		}
	}
	if response.Stop != nil {
		stop := *response.Stop
		stop.Message, truncated = diagnostictext.Truncate(response.Stop.Message, budget)
		stop.MessageTruncated = response.Stop.MessageTruncated || truncated
		candidate.Stop = &stop
	}
	if response.Diagnostics != nil {
		candidate.Diagnostics = append([]outputdiagnostic.OutputDiagnostic(nil), response.Diagnostics...)
		for i := range candidate.Diagnostics {
			candidate.Diagnostics[i].Message, _ = diagnostictext.Truncate(response.Diagnostics[i].Message, budget)
		}
	}
	candidate.ResourceAdmission = resourceview.Truncate(response.ResourceAdmission, budget)
	return candidate
}
