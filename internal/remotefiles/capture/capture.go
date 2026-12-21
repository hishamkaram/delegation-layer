package capture

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/filepaths"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/capture/disposition"
	filereceipt "github.com/hishamkaram/delegation-layer/internal/remotefiles/capture/receipt"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/description"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/filecopy"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/publication"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/opened"
)

// Capture freezes declared output files into a private destination. Its caller
// must prove canonical closure before calling it, limit ctx to the finite
// auxiliary budget, serialize with the capture journal, and persist the receipt
// there only after success. This routine never changes the task outcome.
func Capture(ctx context.Context, source, destination *os.Root, selectors []string, provenance filereceipt.Provenance) (filereceipt.Receipt, error) {
	return CaptureWithLimit(ctx, source, destination, selectors, provenance, manifest.MaxTotalBytes)
}

// CaptureWithLimit applies the caller's remaining aggregate budget during both
// source description and copying; recovery must pass its journal-derived remainder.
func CaptureWithLimit(ctx context.Context, source, destination *os.Root, selectors []string, provenance filereceipt.Provenance, byteLimit int64) (filereceipt.Receipt, error) {
	if byteLimit < 0 || byteLimit > manifest.MaxTotalBytes {
		return filereceipt.Receipt{}, fmt.Errorf("invalid capture byte limit")
	}
	receipt := filereceipt.Receipt{Provenance: provenance, CapturedAt: time.Now().UTC().Format(time.RFC3339Nano), Files: make([]filereceipt.CapturedFile, 0, len(selectors))}
	if err := filepaths.ValidateSelectors(selectors); err != nil {
		return filereceipt.Receipt{}, err
	}
	var total int64
	for _, name := range selectors {
		file := captureSelectedFile(ctx, source, destination, name, byteLimit-total)
		if file.Entry != nil {
			total += file.Entry.Size
		}
		receipt.Files = append(receipt.Files, file)
	}
	receipt.CompletedAt = time.Now().UTC().Format(time.RFC3339Nano)

	return receipt, nil
}

func captureSelectedFile(ctx context.Context, source, destination *os.Root, name string, remaining int64) filereceipt.CapturedFile {
	file := filereceipt.CapturedFile{Path: name, CapturedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if ctx.Err() != nil {
		return disposition.Deadline(file)
	}
	entry, err := description.Describe(ctx, source, name, remaining, nil)
	if pathstate.OnlyMissing(err) {
		file.Status = "absent"
		return file
	}
	if err != nil {
		return disposition.Failure(ctx, file, err)
	}
	if err = copyCaptured(ctx, source, destination, entry); err != nil {
		return disposition.Failure(ctx, file, err)
	}
	file.Status = "captured"
	file.CapturedAt = time.Now().UTC().Format(time.RFC3339Nano)
	file.Entry = &entry
	return file
}

func copyCaptured(ctx context.Context, source, destination *os.Root, entry manifest.Entry) (resultErr error) {
	input, err := opened.OpenRegular(source, entry.Path)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, transferfault.CaptureIO(input.Close())) }()
	return filecopy.Publish(ctx, destination, entry, input, publication.New())
}
