package peerauth

import (
	"context"
	"net"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/localpeer"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/selfassumption"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// These helpers authenticate only a connected peer and immutable record subject.
// Callers retain the actual root pin, validate current endpoint/owner selection,
// and own request deadlines and operation policy. Records alone mint no grant.
// In particular, a resident outlives its original assumption/startup deadline.
func Request(ctx context.Context, conn *net.UnixConn, intent infrastartup.StartupIntent, assumption infrastartup.StartupAssumption, publication infrastartup.OwnerPublication, request ownerframe.OwnerRequest) (resultErr error) {
	defer redactOwnerAuthenticationError(&resultErr)
	if err := ownerAuthenticationContext(ctx); err != nil {
		return err
	}
	if (request.Action == ownerframe.OwnerRuntimeRestart || request.Action == ownerframe.OwnerRuntimeRestartPreflight) && publication.RuntimeRestartProtocol != infraprotocol.RuntimeRestartProtocolVersion {
		return infraprotocol.ErrOwnerIncompatible
	}
	digest, err := publication.Digest(intent, assumption)
	if err != nil {
		return err
	}
	if err = RequestSubject(intent, digest, request); err != nil {
		return err
	}
	if err = RequireBoot(ctx, intent.Inputs.BootID); err != nil {
		return err
	}
	peer, err := localpeer.Read(conn)
	if err != nil {
		return err
	}
	if peer.UID != os.Geteuid() || peer.UID != assumption.UID || peer.PID != request.Client.PID {
		return infraorigin.ErrIdentity
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// This endpoint is the local resident: unlike the remote-server client check,
	// the saved owner must be this exact native self incarnation.
	if err = selfassumption.Validate(assumption, processwatch.ProcessPresent); err != nil {
		return err
	}
	return requireOwnerProcessPresent(ctx, request.Client)
}

func Peer(ctx context.Context, conn *net.UnixConn, intent infrastartup.StartupIntent, assumption infrastartup.StartupAssumption, publication infrastartup.OwnerPublication) (resultErr error) {
	defer redactOwnerAuthenticationError(&resultErr)
	if err := ownerAuthenticationContext(ctx); err != nil {
		return err
	}
	if _, err := publication.Digest(intent, assumption); err != nil {
		return err
	}
	if err := RequireBoot(ctx, intent.Inputs.BootID); err != nil {
		return err
	}
	peer, err := localpeer.Read(conn)
	if err != nil {
		return err
	}
	if peer.UID != os.Geteuid() || peer.UID != assumption.UID || peer.PID != assumption.Process.PID {
		return infraorigin.ErrIdentity
	}
	// No local-self equality here: a real server may be another native process.
	return requireOwnerProcessPresent(ctx, assumption.Process)
}

func ownerAuthenticationContext(ctx context.Context) error {
	if ctx == nil {
		return os.ErrInvalid
	}
	return ctx.Err()
}

// RequireBoot must precede any kernel peer-PID read or process-presence observation.
func RequireBoot(ctx context.Context, savedBootID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	bootID, err := bootid.Current()
	if err != nil {
		return err
	}
	if bootid.Compare(savedBootID, bootID) != bootid.Same {
		return infraorigin.ErrIdentity
	}
	return ctx.Err()
}

func requireOwnerProcessPresent(ctx context.Context, identity infrastartup.ProcessIdentity) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	reference, err := identity.Reference()
	if err != nil {
		return err
	}
	present, err := processwatch.ProcessPresent(reference)
	if err != nil {
		return err
	}
	if !present {
		return infraorigin.ErrIdentity
	}
	return ctx.Err()
}

func RequestSubject(intent infrastartup.StartupIntent, publicationDigest string, request ownerframe.OwnerRequest) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if err := request.Owner.ValidateIntent(intent); err != nil {
		return err
	}
	if request.RootID != intent.Inputs.RootID || request.PublicationSHA256 != publicationDigest {
		return infraorigin.ErrIdentity
	}
	return nil
}

// Reply checks data echoes only, never liveness/readiness.
// The caller must authenticate the socket and retain the current pinned owner.
func Reply(intent infrastartup.StartupIntent, assumption infrastartup.StartupAssumption, publication infrastartup.OwnerPublication, request ownerframe.OwnerRequest, reply ownerframe.OwnerReply) (resultErr error) {
	defer redactOwnerAuthenticationError(&resultErr)
	digest, err := publication.Digest(intent, assumption)
	if err != nil {
		return err
	}
	if err = RequestSubject(intent, digest, request); err != nil {
		return err
	}
	if err = reply.Validate(); err != nil {
		return err
	}
	if !reply.MatchesRequestedSubject(request) {
		return infraorigin.ErrIdentity
	}
	if ownerframe.OwnPreparationAction(request.Action) {
		expected := infraorigin.Record{Root: intent.Inputs.Root, RootID: intent.Inputs.RootID}
		// A refused own operation may omit its target; accepted replies cannot,
		// as required by the wire DTO's canonical own-subject validation.
		if reply.Target != (infraorigin.Record{}) && reply.Target != expected {
			return infraorigin.ErrIdentity
		}
	} else if reply.Target != request.Target {
		return infraorigin.ErrIdentity
	}
	return nil
}

type ownerAuthenticationError struct{ cause error }

func (ownerAuthenticationError) Error() string   { return "infrastructure owner authentication failed" }
func (e ownerAuthenticationError) Unwrap() error { return e.cause }
func redactOwnerAuthenticationError(result *error) {
	if *result != nil {
		*result = ownerAuthenticationError{cause: *result}
	}
}
