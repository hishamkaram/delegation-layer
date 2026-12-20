package result

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	obscache "github.com/hishamkaram/delegation-layer/internal/remote/observation"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/resultread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
	taskreadiness "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/readiness"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

// ContentPreview retains bounded bytes only after the complete sealed payload
// has matched its canonical descriptor. It is never cached by the workbench.
type ContentPreview struct {
	Data       []byte
	TotalBytes int64
	Truncated  bool
}

func Read(ctx context.Context, a commandinput.Values, limit int64, registry func() predicate.Registry, client func() remotecommands.Client) (ContentPreview, error) {
	if limit == 0 {
		limit = logrange.MaxBytes
	}
	if limit < 1 || limit > logrange.MaxBytes {
		return ContentPreview{}, errors.New("result preview limit must be between 1 and 65536 bytes")
	}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return ContentPreview{}, err
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if err != nil {
		return ContentPreview{}, err
	}
	if strings.HasPrefix(a.TaskID, "remote:") {
		return readRemoteResult(ctx, a, reader, limit, client)
	}
	facts, observation, readErr := taskreadiness.ReadPassiveTaskObservation(ctx, reader, a.TaskID)
	if readErr != nil {
		return ContentPreview{}, errors.Join(readErr, reader.Close())
	}
	if observation.Publication != task.PublicationCommitted || facts.Inspection == nil || facts.Inspection.Outcome == nil {
		return ContentPreview{}, errors.Join(errors.New("committed result unavailable; inspect or collect the task first"), reader.Close())
	}
	descriptor := facts.Inspection.Outcome.Payload
	file, err := reader.OpenTaskPayload(ctx, a.TaskID, descriptor)
	if err != nil {
		return ContentPreview{}, errors.Join(err, reader.Close())
	}
	result, readErr := readPublishedPrefix(ctx, file, descriptor, limit)
	return result, errors.Join(readErr, file.Close(), reader.Close())
}

func readRemoteResult(ctx context.Context, a commandinput.Values, reader *taskdir.ReadOnlyStore, limit int64, client func() remotecommands.Client) (ContentPreview, error) {
	id, err := remoteprotocol.ParseHandle(a.TaskID)
	if err != nil {
		return ContentPreview{}, errors.Join(err, reader.Close())
	}
	var intent remoteprotocol.Intent
	err = reader.ReadCanonicalRemoteRecord(ctx, id, true, false, "intent.json", &intent)
	if err != nil {
		return ContentPreview{}, errors.Join(err, reader.Close())
	}
	observation, readErr := obscache.ReadLast(ctx, reader, id, intent)
	if err = errors.Join(readErr, reader.Close()); err != nil {
		return ContentPreview{}, err
	}
	var response controlresponse.Envelope
	if err = json.Unmarshal(observation.Response.Envelope, &response); err != nil {
		return ContentPreview{}, err
	}
	if response.Publication != task.PublicationCommitted.String() || response.Outcome == nil || response.Outcome.Verdict != task.VerdictCommitted {
		return ContentPreview{}, errors.New("committed remote result unavailable in origin observation; inspect or collect the remote task first")
	}
	if response.RootID != intent.Destination.RootID || response.TaskID != id || response.Outcome.RootID != response.RootID || response.Outcome.TaskID != id {
		return ContentPreview{}, taskfault.ErrIdentityMismatch
	}
	if err = taskoutcome.ValidateOutcomeRecord(response.Outcome); err != nil {
		return ContentPreview{}, err
	}
	transferContext, cancel := context.WithTimeout(ctx, remote.DefaultTransferTimeout)
	defer cancel()
	file, err := client().PayloadReader(transferContext, a.Root, a.TaskID, response.Outcome.Payload)
	if err != nil {
		return ContentPreview{}, err
	}
	return readPublishedPrefix(transferContext, file, response.Outcome.Payload, limit)
}

func readPublishedPrefix(ctx context.Context, source io.Reader, descriptor taskpayload.PayloadDescriptor, limit int64) (ContentPreview, error) {
	observed, err := resultread.Read(ctx, source, descriptor, 0, limit)
	if err != nil {
		return ContentPreview{}, err
	}
	return ContentPreview{Data: observed.Data, TotalBytes: descriptor.Length, Truncated: descriptor.Length > limit}, nil
}
