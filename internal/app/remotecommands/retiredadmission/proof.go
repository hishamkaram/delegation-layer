package retiredadmission

import (
	"context"
	"errors"

	remotetombstone "github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Stores is the frontend's authority for opening root handles. Pinned
// calls must never initialize state and must validate the pin before returning.
type Stores interface {
	Open(context.Context, string, bool, *taskdir.RootPin) (*taskdir.Store, error)
	Read(context.Context, string, *taskdir.RootPin) (*taskdir.ReadOnlyStore, error)
}

type Projection interface {
	Retired(context.Context, taskdir.RootPin, remoteprotocol.Request, remoteprotocol.Response, error) remoteprotocol.Response
}

type Proof struct {
	Stores Stores
	Local  Projection
}

// Admit proves an already admitted identity before projecting facts
// without entering workspace validation or recovery. The adapter retains full
// error projection, including concrete faults joined to a retired cwd failure.
//
// The request and tombstone reads only select this path; an absent one is
// not retired and issues no proof. Reporting the task as created is acting
// acceptance, so the bound request, its closure and the tombstone are each
// proven before it, and every refusal decided from them after that proof.
func (c Proof) Admit(ctx context.Context, pin taskdir.RootPin, request remoteprotocol.Request, response remoteprotocol.Response, cause error) (result remoteprotocol.Response, retired bool, resultErr error) {
	reader, err := c.Stores.Read(ctx, request.Root, &pin)
	if err != nil {
		return response, false, err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	stored, err := reader.ReadTaskRequest(ctx, request.TaskID)
	if task.RecordAbsent(err) {
		return response, false, nil
	}
	if err != nil {
		return response, false, err
	}
	_, present, err := remotetombstone.ReadRetirement(ctx, reader, request.TaskID, remotedata.Destination)
	if err != nil || !present {
		return response, false, err
	}
	// The durable inspection under this answer barriers the task directory
	// after its reads, which proves the request read above as well.
	closed, err := reader.ProveRemoteTaskClosed(ctx, request.TaskID)
	if err != nil {
		return response, false, err
	}
	if stored.Remote == nil || request.IntentSHA256 == "" || stored.Remote.IntentSHA256 != request.IntentSHA256 {
		return response, false, remoteprotocol.ErrIdentity
	}
	if !closed {
		return response, false, remoteprotocol.ErrAcceptanceUnknown
	}
	if err = c.proveDestinationTombstone(ctx, pin, request, stored.Remote.StorageLayout); err != nil {
		return response, false, err
	}
	response.TaskRecord = "created"
	response.Existing = true
	response.RequestSHA256 = request.IntentSHA256
	response.Diagnostics = append(response.Diagnostics, "destination_retired")
	// Settle this reader before projection: cleanup cannot downgrade proved
	// acceptance to the caller's earlier not_created response.
	cause = errors.Join(cause, reader.Close())
	return c.Local.Retired(ctx, pin, request, response, cause), true, nil
}

// proveDestinationTombstone proves the tombstone the passive read found,
// through the owner store that holds its journal.
func (c Proof) proveDestinationTombstone(ctx context.Context, pin taskdir.RootPin, request remoteprotocol.Request, layout taskremote.RemoteDataLayout) (resultErr error) {
	store, err := c.Stores.Open(ctx, request.Root, false, &pin)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	_, err = remotetombstone.ProveTombstone(ctx, store, request.TaskID, remotedata.Destination, layout)
	return err
}
