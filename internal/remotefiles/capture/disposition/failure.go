package disposition

import (
	"context"
	"errors"

	filereceipt "github.com/hishamkaram/delegation-layer/internal/remotefiles/capture/receipt"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
)

func Deadline(file filereceipt.CapturedFile) filereceipt.CapturedFile {
	file.Status, file.Reason = "incomplete", "capture_deadline"
	return file
}

func DestinationUnavailable(file filereceipt.CapturedFile) filereceipt.CapturedFile {
	file.Status, file.Reason = "incomplete", "destination_unavailable"
	return file
}

func IO(file filereceipt.CapturedFile) filereceipt.CapturedFile {
	file.Status, file.Reason = "incomplete", "io_error"
	return file
}

func Failure(ctx context.Context, file filereceipt.CapturedFile, err error) filereceipt.CapturedFile {
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return Deadline(file)
	}
	var ioFailure *transferfault.CaptureIOError
	if errors.As(err, &ioFailure) {
		return IO(file)
	}
	var invalid *transferfault.SourceValidityError
	if errors.As(err, &invalid) {
		file.Status, file.Reason = "rejected", invalid.Reason()
		if invalid.Reason() == "aggregate_byte_limit" {
			file.Status = "over_budget"
		}
		return file
	}
	return IO(file)
}
