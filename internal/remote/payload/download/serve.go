package download

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/capturerecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	filereceipt "github.com/hishamkaram/delegation-layer/internal/remotefiles/capture/receipt"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/opened"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

type remoteArtifact struct {
	Entry      filemanifest.Entry
	File       *os.File
	Capture    *filereceipt.CapturedFile
	Provenance *filereceipt.Provenance
}

// Download helpers select sealed evidence and never read mutable workspace outputs.
func downloadRemotePayload(ctx context.Context, reader *taskdir.ReadOnlyStore, request remoteprotocol.Request, response remoteprotocol.Response, evidence taskfacts.TaskEvidence) remoteprotocol.Response {
	entry, file, err := openRemotePayload(ctx, reader, request.TaskID, evidence)
	if err == nil {
		response, err = readRemoteDownload(request, response, entry, file)
		err = errors.Join(err, file.Close())
	}
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("download_failed", err)
	}
	return response
}

func openRemoteDownload(ctx context.Context, root *os.Root, request remoteprotocol.Request, binding *taskremote.RemoteBinding) (artifact remoteArtifact, resultErr error) {
	selector := request.Transfer.Selector
	name, ok := strings.CutPrefix(selector, "output:")
	if !ok {
		return artifact, fmt.Errorf("unknown download selector")
	}
	receipt, err := capturerecord.ReadCapturePassive(ctx, root, request.Expected.RootID, request.TaskID)
	if err != nil {
		return artifact, err
	}
	if binding == nil || receipt.Provenance.OriginRootID != binding.OriginRootID || receipt.Provenance.InputSHA256 != binding.InputSHA256 {
		return artifact, taskfault.ErrIdentityMismatch
	}
	captured, err := selectedRemoteCapture(receipt, name)
	if err != nil {
		return artifact, err
	}
	artifact.Capture = &captured
	artifact.Provenance = &receipt.Provenance
	if captured.Status != "captured" {
		return artifact, nil
	}
	artifact.Entry = *captured.Entry
	captureRoot, err := remotedata.Open(binding.StorageLayout, request.Root, request.Expected.RootID, request.TaskID, remotedata.Outputs, false)
	if err != nil {
		return artifact, err
	}
	artifact.File, err = opened.OpenRegular(captureRoot, artifact.Entry.Path)
	err = errors.Join(err, captureRoot.Close())
	if err != nil && artifact.File != nil {
		err = errors.Join(err, artifact.File.Close())
		artifact.File = nil
	}
	return artifact, err
}

func readRemoteDownload(request remoteprotocol.Request, response remoteprotocol.Response, entry filemanifest.Entry, file *os.File) (remoteprotocol.Response, error) {
	if request.Transfer.Offset > entry.Size || request.Transfer.Length > remoteprotocol.MaxDataBytes || request.Transfer.Length > entry.Size-request.Transfer.Offset {
		return response, remoteprotocol.ErrProtocol
	}
	response.Transfer = &remoteprotocol.TransferReceipt{Availability: "available", Descriptor: remoteprotocol.Descriptor{Name: entry.Path, Length: entry.Size, SHA256: entry.SHA256, Executable: entry.Executable}, Offset: request.Transfer.Offset, Complete: request.Transfer.Offset == entry.Size}
	if request.Transfer.Length == 0 {
		return response, nil
	}
	response.Data = make([]byte, int(request.Transfer.Length))
	n, err := file.ReadAt(response.Data, request.Transfer.Offset)
	if err != nil {
		return response, err
	}
	response.Transfer.Length = int64(n)
	response.Transfer.Offset += int64(n)
	response.Transfer.Complete = response.Transfer.Offset == entry.Size
	return response, nil
}

func openRemotePayload(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, evidence taskfacts.TaskEvidence) (filemanifest.Entry, *os.File, error) {
	if evidence.Inspection == nil || evidence.Inspection.Outcome == nil {
		return filemanifest.Entry{}, nil, fmt.Errorf("sealed payload unavailable")
	}
	descriptor := evidence.Inspection.Outcome.Payload
	entry := filemanifest.Entry{Path: descriptor.Basename, Size: descriptor.Length, SHA256: descriptor.SHA256}
	file, err := reader.OpenTaskPayload(ctx, id, descriptor)
	return entry, file, err
}

func selectedRemoteCapture(receipt filereceipt.Receipt, name string) (filereceipt.CapturedFile, error) {
	for _, file := range receipt.Files {
		if file.Path == name {
			return file, nil
		}
	}
	return filereceipt.CapturedFile{}, os.ErrNotExist
}

func Download(ctx context.Context, reader *taskdir.ReadOnlyStore, request remoteprotocol.Request, response remoteprotocol.Response) (result remoteprotocol.Response) {
	stored, requestErr := reader.ReadTaskRequest(ctx, request.TaskID)
	if failure := request.BindingFailure(stored, requestErr); failure != nil {
		response.Failure = failure
		return response
	}
	evidence, err := reader.ReadTaskEvidence(ctx, request.TaskID)
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("evidence_unavailable", err)
		return response
	}
	if request.Transfer.Selector == "payload" {
		return downloadRemotePayload(ctx, reader, request, response, evidence)
	}
	root, err := os.OpenRoot(request.Root)
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("state_unavailable", err)
		return response
	}
	artifact, err := openRemoteDownload(ctx, root, request, stored.Remote)
	retired, err := retiredDownload(ctx, reader, request.TaskID, err)
	if retired {
		response.Transfer = &remoteprotocol.TransferReceipt{Availability: "retired", Descriptor: remoteprotocol.Descriptor{
			Name: strings.TrimPrefix(request.Transfer.Selector, "output:"), Length: artifact.Entry.Size,
			SHA256: artifact.Entry.SHA256, Executable: artifact.Entry.Executable,
		}}
	}

	if err == nil {
		if artifact.File != nil {
			response, err = readRemoteDownload(request, response, artifact.Entry, artifact.File)
			err = errors.Join(err, artifact.File.Close())
		} else if artifact.Capture != nil && response.Transfer == nil {
			response.Transfer = &remoteprotocol.TransferReceipt{Availability: artifact.Capture.Status, Descriptor: remoteprotocol.Descriptor{Name: artifact.Capture.Path}}
		}
		if response.Transfer != nil {
			response.Transfer.Capture = artifact.Capture
			response.Transfer.Provenance = artifact.Provenance
		}
	}
	err = errors.Join(err, root.Close())
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("download_failed", fmt.Errorf("selected artifact %q: %w", request.Transfer.Selector, err))
	}
	return response
}

// An absent artifact becomes retired only when every failure is absence.
// Joined close or evidence faults remain visible to the caller.
func retiredDownload(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, artifactErr error) (bool, error) {
	if !task.RecordAbsent(artifactErr) {
		return false, artifactErr
	}
	_, retired, err := tombstone.ReadRetirement(ctx, reader, id, remotedata.Destination)
	if err != nil {
		return false, errors.Join(artifactErr, err)
	}
	if retired {
		return true, nil
	}
	return false, artifactErr
}
