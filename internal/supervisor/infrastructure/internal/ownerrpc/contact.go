package ownerrpc

import (
	"bufio"
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contactio"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchange"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/peerauth"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/sockets"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The caller owns the borrowed reader and actual pin throughout this one contact.
// Immutable records and fresh native observations bind the request; no contact
// snapshot selects a new head or certifies private-supervisor readiness.
// A failed write attempt without a verified reply has an unknown outcome and
// must never authorize a fresh Start. Verified replies survive cleanup errors;
// callers must retain that known outcome alongside any cleanup diagnostic.
func Contact(ctx context.Context, store *taskdir.ReadOnlyStore, pin taskdir.RootPin, request ownerframe.OwnerRequest) (reply ownerframe.OwnerReply, resultErr error) {
	verified := false
	var contextErr, cleanupErr error
	defer func() { reply, resultErr = exchange.Complete(verified, reply, resultErr, contextErr, cleanupErr) }()
	operation, cancel, err := contactio.Context(ctx, request)
	if err != nil {
		return ownerframe.OwnerReply{}, err
	}
	defer cancel()
	intent, assumption, publication, err := Records(operation, store, pin, request)
	if err != nil {
		return ownerframe.OwnerReply{}, err
	}
	// The current boot was checked before observing this native PID incarnation.
	if err = peerauth.Client(request.Client); err != nil {
		return ownerframe.OwnerReply{}, err
	}
	unixConnection, err := contactio.Dial(operation, publication.Endpoint.Path)
	if err != nil {
		return ownerframe.OwnerReply{}, err
	}
	finish := contactio.WatchCancellation(operation, unixConnection)
	defer func() {
		cleanupErr = errors.Join(finish(), unixConnection.Close())
		if resultErr != nil {
			contextErr = contactio.ContextError(operation)
		}
	}()
	if err = peerauth.Peer(operation, unixConnection, intent, assumption, publication); err != nil {
		return ownerframe.OwnerReply{}, err
	}
	if err = sockets.RequireLive(operation, store, pin, publication.Endpoint); err != nil {
		return ownerframe.OwnerReply{}, err
	}
	if err = ownerframe.WriteOwnerFrame(unixConnection, request); err != nil {
		return ownerframe.OwnerReply{}, err
	}
	reply, err = ownerframe.ReadOwnerFrame[ownerframe.OwnerReply](bufio.NewReader(unixConnection))
	if err != nil {
		return ownerframe.OwnerReply{}, err
	}
	if err = peerauth.Reply(intent, assumption, publication, request, reply); err != nil {
		return ownerframe.OwnerReply{}, err
	}
	if err = VerifyReplyRecords(operation, store, pin, request, reply); err != nil {
		return ownerframe.OwnerReply{}, err
	}
	verified = true
	return reply, nil
}

// An authenticated explicit initial failure may outlive its listener. Only the
// original published socket or its owned absence is accepted; no readiness is
// inferred, and replacements or changed canonical subjects remain unknown.
func VerifyReplyRecords(ctx context.Context, store *taskdir.ReadOnlyStore, pin taskdir.RootPin, request ownerframe.OwnerRequest, reply ownerframe.OwnerReply) error {
	intent, assumption, publication, err := readOwnerContactBinding(ctx, store, pin, request)
	if err != nil {
		return err
	}
	if err = peerauth.Reply(intent, assumption, publication, request, reply); err != nil {
		return err
	}
	if reply.InitialFailureFor(request, intent) {
		return sockets.RequireClosedOrMatching(ctx, store, pin, publication.Endpoint)
	}
	return sockets.RequireLive(ctx, store, pin, publication.Endpoint)
}

func Records(ctx context.Context, store *taskdir.ReadOnlyStore, pin taskdir.RootPin, request ownerframe.OwnerRequest) (infrastartup.StartupIntent, infrastartup.StartupAssumption, infrastartup.OwnerPublication, error) {
	intent, assumption, publication, err := readOwnerContactBinding(ctx, store, pin, request)
	if err == nil {
		err = sockets.RequireLive(ctx, store, pin, publication.Endpoint)
	}
	if err != nil {
		return infrastartup.StartupIntent{}, infrastartup.StartupAssumption{}, infrastartup.OwnerPublication{}, err
	}
	return intent, assumption, publication, nil
}

func readOwnerContactBinding(ctx context.Context, store *taskdir.ReadOnlyStore, pin taskdir.RootPin, request ownerframe.OwnerRequest) (infrastartup.StartupIntent, infrastartup.StartupAssumption, infrastartup.OwnerPublication, error) {
	var zeroIntent infrastartup.StartupIntent
	var zeroAssumption infrastartup.StartupAssumption
	var zeroPublication infrastartup.OwnerPublication
	intent, err := Intent(ctx, store, pin, request.Owner)
	if err != nil {
		return zeroIntent, zeroAssumption, zeroPublication, err
	}
	assumption, err := startupread.PassiveAssumption(ctx, store, request.Owner)
	if err != nil {
		return zeroIntent, zeroAssumption, zeroPublication, err
	}
	publication, err := startupread.PassivePublication(ctx, store, request.Owner)
	if err != nil {
		return zeroIntent, zeroAssumption, zeroPublication, err
	}
	digest, err := publication.Digest(intent, assumption)
	if err != nil {
		return zeroIntent, zeroAssumption, zeroPublication, err
	}
	if err = peerauth.RequestSubject(intent, digest, request); err != nil {
		return zeroIntent, zeroAssumption, zeroPublication, err
	}
	return intent, assumption, publication, nil
}

func Intent(ctx context.Context, store *taskdir.ReadOnlyStore, pin taskdir.RootPin, reference infrastartup.StartupReference) (infrastartup.StartupIntent, error) {
	current, err := store.PinRootContext(ctx)
	if err != nil {
		return infrastartup.StartupIntent{}, err
	}
	if !current.Equal(pin) {
		return infrastartup.StartupIntent{}, infraorigin.ErrIdentity
	}
	intent, found, err := startupread.LatestIntent(ctx, store)
	if err != nil {
		return infrastartup.StartupIntent{}, err
	}
	if !found {
		return infrastartup.StartupIntent{}, os.ErrNotExist
	}
	bootID, err := bootid.Current()
	if err != nil {
		return infrastartup.StartupIntent{}, err
	}
	if err = rootidentity.ValidateCurrentIntent(intent, pin, bootID); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	if err = reference.ValidateIntent(intent); err != nil {
		return infrastartup.StartupIntent{}, err
	}
	return intent, nil
}
