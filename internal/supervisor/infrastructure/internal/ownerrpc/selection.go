package ownerrpc

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchange"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Classified(ctx context.Context, store *taskdir.ReadOnlyStore, pin taskdir.RootPin, request ownerframe.OwnerRequest) (ownerframe.OwnerReply, error) {
	reply, err := Contact(ctx, store, pin, request)
	if reply == (ownerframe.OwnerReply{}) {
		return reply, err
	}
	return reply, errors.Join(err, exchange.ReplyCause(reply.Code))
}

// Selection is a short-lived observation, not another owner head. Contact
// rereads the same subject before sending and after receiving its bound reply.
// A finite caller deadline owns this contact independently of startup expiry.

// A bound selection refuses a replacement before reading its owner records.
// Zero keeps the public client's ordinary current-owner selection behavior.
func Select(ctx context.Context, store *taskdir.ReadOnlyStore, action ownerframe.OwnerAction, expected infrastartup.StartupReference) (ownerframe.OwnerRequest, taskdir.RootPin, error) {
	if ctx == nil || store == nil {
		return ownerframe.OwnerRequest{}, taskdir.RootPin{}, os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return ownerframe.OwnerRequest{}, taskdir.RootPin{}, err
	}
	deadline, finite := ctx.Deadline()
	if !finite {
		return ownerframe.OwnerRequest{}, taskdir.RootPin{}, os.ErrInvalid
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return ownerframe.OwnerRequest{}, pin, err
	}
	intent, present, err := startupread.LatestIntent(ctx, store)
	if err != nil {
		return ownerframe.OwnerRequest{}, pin, err
	}
	if !present {
		return ownerframe.OwnerRequest{}, pin, os.ErrNotExist
	}
	boot, err := bootid.Current()
	if err != nil {
		return ownerframe.OwnerRequest{}, pin, err
	}
	if err = rootidentity.ValidateCurrentIntent(intent, pin, boot); err != nil {
		return ownerframe.OwnerRequest{}, pin, err
	}
	if expected != (infrastartup.StartupReference{}) {
		reference, referenceErr := infrastartup.ReferenceStartup(intent)
		if referenceErr != nil {
			return ownerframe.OwnerRequest{}, pin, referenceErr
		}
		if reference != expected {
			return ownerframe.OwnerRequest{}, pin, task.ErrLockBusy
		}
	}
	return requestForCurrentOwner(ctx, store, pin, intent, action, deadline)
}

func requestForCurrentOwner(ctx context.Context, store *taskdir.ReadOnlyStore, pin taskdir.RootPin, intent infrastartup.StartupIntent, action ownerframe.OwnerAction, deadline time.Time) (ownerframe.OwnerRequest, taskdir.RootPin, error) {
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		return ownerframe.OwnerRequest{}, pin, err
	}
	assumption, err := startupread.PassiveAssumption(ctx, store, reference)
	if err != nil {
		return ownerframe.OwnerRequest{}, pin, err
	}
	publication, err := startupread.PassivePublication(ctx, store, reference)
	if err != nil {
		return ownerframe.OwnerRequest{}, pin, err
	}
	if (action == ownerframe.OwnerRuntimeRestart || action == ownerframe.OwnerRuntimeRestartPreflight) && publication.RuntimeRestartProtocol != infraprotocol.RuntimeRestartProtocolVersion {
		return ownerframe.OwnerRequest{}, pin, infraprotocol.ErrOwnerIncompatible
	}
	digest, err := publication.Digest(intent, assumption)
	if err != nil {
		return ownerframe.OwnerRequest{}, pin, err
	}
	self, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		return ownerframe.OwnerRequest{}, pin, err
	}
	request := ownerframe.OwnerRequest{
		Protocol: ownerwire.Protocol, RootID: pin.RootID(), Owner: reference,
		PublicationSHA256: digest, Client: infrastartup.ProcessIdentity{PID: self.PID(), StartToken: self.StartToken()},
		Action: action, Deadline: deadline.UTC().Format(time.RFC3339Nano),
	}
	if action == ownerframe.OwnerRuntimeRestartPreflight {
		request.Context = intent.Inputs.Context
	}
	return request, pin, nil
}
