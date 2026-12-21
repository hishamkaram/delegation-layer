package taskread

import (
	"errors"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func Validate(request Request) error {
	if err := taskdigest.ValidateSHA256(request.ExpectedRoot); err != nil {
		return err
	}
	if request.Offset < 0 || len(request.Cursor) > 4096 || len(request.Search) > 512 || request.Limit < 0 {
		return errors.New("task read exceeds request bounds")
	}
	if request.Operation == List {
		if request.TaskID != "" || request.Limit > 200 {
			return errors.New("task list requires no task ID and a limit of 1..200")
		}
	} else if err := recordid.ValidateTaskID(request.TaskID); err != nil {
		return err
	}
	return validateOperation(request)
}

func validateOperation(request Request) error {
	switch request.Operation {
	case List, Show, Status, Events:
		return nil
	case Logs:
		if request.Stream != "" && request.Stream != "stdout" && request.Stream != "stderr" {
			return errors.New("log stream must be stdout or stderr")
		}
		if request.Limit > 65536 {
			return errors.New("log range limit exceeds 65536 bytes")
		}
		return nil
	case Result:
		if request.Descriptor == nil || request.Limit > 65536 {
			return errors.New("result read requires descriptor and at most 65536 bytes")
		}
		return taskpayload.ValidatePayloadDescriptor(*request.Descriptor)
	default:
		return errors.New("unsupported task read operation")
	}
}
