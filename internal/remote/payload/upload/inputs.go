package upload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/opened"
	filestream "github.com/hishamkaram/delegation-layer/internal/remotefiles/stream"
)

// UploadInputs sends the frozen manifest and resumes from destination receipts.
func UploadInputs(ctx context.Context, coordinator remote.Coordinator, intent remoteprotocol.Intent, manifest filemanifest.Manifest, source *os.Root) (string, error) {
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		return "", err
	}
	request := remoteprotocol.Request{StorageLayout: intent.StorageLayout, IntentSHA256: digest, Version: remoteprotocol.ProtocolVersion, Operation: remoteprotocol.StageBegin, Expected: &intent.Destination, Root: intent.Destination.Root, TaskID: intent.TaskID, Manifest: &manifest}
	if _, err = coordinator.Call(ctx, request); err != nil {
		return "", err
	}
	for _, entry := range manifest.Entries {
		if err = uploadRemoteFile(ctx, coordinator, request, entry, source); err != nil {
			return "", err
		}
	}
	request.Manifest = nil
	request.Operation = remoteprotocol.StageCommit
	request.Transfer = &remoteprotocol.TransferRequest{Selector: "inputs"}
	response, err := coordinator.Call(ctx, request)
	if err != nil {
		return "", err
	}
	if response.Transfer == nil || !response.Transfer.Complete {
		return "", fmt.Errorf("remote inputs have no complete receipt")
	}
	return response.Transfer.Descriptor.Name, nil
}

func uploadRemoteFile(ctx context.Context, coordinator remote.Coordinator, base remoteprotocol.Request, entry filemanifest.Entry, source *os.Root) (resultErr error) {
	base.Manifest = nil
	base.Transfer = &remoteprotocol.TransferRequest{Selector: "input:" + entry.Path}
	response, err := coordinator.Call(ctx, base)
	if err != nil {
		return err
	}
	if response.Transfer == nil || response.Transfer.Offset < 0 || response.Transfer.Offset > entry.Size {
		return remoteprotocol.ErrProtocol
	}
	file, err := opened.OpenRegular(source, entry.Path)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	offset := response.Transfer.Offset
	if _, err = file.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	buffer := make([]byte, filestream.MaxChunkBytes)
	for offset < entry.Size {
		n, readErr := file.Read(buffer)
		if n > 0 {
			base.Operation = remoteprotocol.StageChunk
			base.Transfer.Offset = offset
			base.Transfer.Length = int64(n)
			base.Data = buffer[:n]
			sent, sendErr := coordinator.Call(ctx, base)
			if sendErr != nil {
				return sendErr
			}
			if sent.Transfer == nil || sent.Transfer.Offset != offset+int64(n) {
				return remoteprotocol.ErrProtocol
			}
			offset += int64(n)
		}
		if readErr != nil {
			return readErr
		}
	}
	return nil
}
