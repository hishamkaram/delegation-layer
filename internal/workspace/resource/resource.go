// Package resource owns the durable journal for a managed workspace and its uses.
package resource

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	"github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/requestbinding"
)

// Resource is the handle to the one authoritative workspace journal. Every
// mutation is serialized by the stable ControlDir lock; callers must perform
// external Git and lifetime work outside the short record transaction.
type Resource struct {
	control *taskdir.ControlDir
	store   *taskdir.Store
	request registrationcontract.ResourceRequest
	// reading is what this handle's read methods do with the records they
	// read. The zero value proves them; only a report handle observes.
	reading taskdir.ControlReading
	// borrowed marks a Reporting view, whose control its origin closes.
	borrowed bool
}

// EstablishResource binds the intended task/request to exactly one workspace
// before provisioning. Concurrent identical admissions adopt the same winner.
func EstablishResource(ctx context.Context, store *taskdir.Store, request registrationcontract.ResourceRequest) (*Resource, error) {
	if store == nil {
		return nil, errors.New("nil task store")
	}
	if err := requestbinding.Validate(request, store.RootID); err != nil {
		return nil, err
	}
	winner, err := inventory.Establish(ctx, store, request)
	if err != nil {
		return nil, err
	}
	// The task-scoped registry winner is authoritative for a replay. The
	// caller's generated workspace ID is not a second identity source.
	request.WorkspaceID = winner.WorkspaceID

	control, err := store.OpenWorkspace(ctx, request.WorkspaceID, true)
	if err != nil {
		return nil, err
	}
	if err = control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if _, putErr := tx.Put(requestbinding.Name, request); putErr != nil {
			return putErr
		}
		return tx.Verify(requestbinding.Name, request)
	}); err != nil {
		return nil, errors.Join(err, control.Close())
	}
	return &Resource{control: control, store: store, request: request}, nil
}

// BindAdmission immutably binds an additional task admission to this
// workspace before the caller performs reservation or external work. The
// root task inventory remains the sole TaskID-to-workspace authority.
func (r *Resource) BindAdmission(ctx context.Context, taskID, requestSHA256 string) error {
	if r == nil || r.store == nil || r.control == nil {
		return errors.New("resource is not attached to a store")
	}
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := errors.Join(recordid.ValidateTaskID(taskID), taskdigest.ValidateSHA256(requestSHA256)); err != nil {
		return err
	}
	if err := requestbinding.Validate(r.request, r.store.RootID); err != nil {
		return wrecord.ClassifyStored(err)
	}
	return inventory.Bind(ctx, r.store, r.request, taskID, requestSHA256)
}

// ValidateInventory checks this canonical request against the existing root
// registry winner under this handle's reading, so a report handle issues no
// barrier. It reads/verifies only; LoadResource intentionally keeps its
// separate contract. Caller owns Resource, its control and the borrowed Store.
// Missing or mismatched inventory is a fault, never permission or repair.
func (r *Resource) ValidateInventory(ctx context.Context) error {
	if r == nil || r.store == nil || r.control == nil || ctx == nil {
		return os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := requestbinding.Validate(r.request, r.store.RootID); err != nil {
		return wrecord.ClassifyStored(err)
	}
	return inventory.Validate(ctx, r.store, r.request, r.reading)
}

// LoadResource opens existing resource facts without creating operational
// state. The request record is the workspace-local identity authority.
func LoadResource(ctx context.Context, store *taskdir.Store, id string) (*Resource, error) {
	return loadResource(ctx, store, id, taskdir.ProveControlReads)
}

func loadResource(ctx context.Context, store *taskdir.Store, id string, reading taskdir.ControlReading) (*Resource, error) {
	if store == nil {
		return nil, errors.New("nil task store")
	}
	control, err := store.OpenWorkspace(ctx, id, false)
	if err != nil {
		return nil, err
	}
	request, err := readRequest(ctx, control, reading)
	if err != nil {
		return nil, errors.Join(err, control.Close())
	}
	if err = requestbinding.Validate(request, store.RootID); err != nil {
		return nil, errors.Join(wrecord.ClassifyStored(err), control.Close())
	}
	if err = requestbinding.Match(request, id); err != nil {
		return nil, prooferr.Classify(err, control.Close())
	}
	return &Resource{control: control, store: store, request: request, reading: reading}, nil
}

// ReadResourceRequest observes only the immutable workspace identity through
// a passive task-store reader. Its validation belongs to the journal owner,
// exactly as for LoadResource, without opening a mutable control handle.
func ReadResourceRequest(ctx context.Context, reader *taskdir.ReadOnlyStore, id string) (registrationcontract.ResourceRequest, error) {
	var request registrationcontract.ResourceRequest
	data, err := reader.ReadWorkspaceRequestBytes(ctx, id)
	if err != nil {
		return request, err
	}
	if err = controlrecord.DecodeStrict(data, &request); err != nil {
		return request, wrecord.ClassifyStored(err)
	}
	if err = requestbinding.Validate(request, reader.RootID()); err != nil {
		return request, wrecord.ClassifyStored(err)
	}
	if err = requestbinding.Match(request, id); err != nil {
		return request, err
	}
	return request, requestbinding.ValidateEncoding(request, data)
}

func (r *Resource) Request() registrationcontract.ResourceRequest { return r.request }

// Close releases the journal this handle opened. A borrowed report view
// refuses: its origin still uses that journal.
func (r *Resource) Close() error {
	if r == nil || r.control == nil {
		return os.ErrClosed
	}
	if r.borrowed {
		return wrecord.ErrReportHandle
	}
	return r.control.Close()
}

// ResourceIDs lists committed root inventory entries, not guessed directories.
// The listing is a report: it checks the inventory and proves none of it.
func ResourceIDs(ctx context.Context, store *taskdir.Store) (ids []string, resultErr error) {
	if store == nil {
		return nil, errors.New("nil task store")
	}
	return inventory.IDs(ctx, store)
}

// TaskRegistrationPresent reports whether the root registry names taskID. It
// observes the name only: any record, valid or not, keeps the task bound.
func TaskRegistrationPresent(ctx context.Context, store *taskdir.Store, taskID string) (bool, error) {
	if store == nil {
		return false, os.ErrInvalid
	}
	if err := recordid.ValidateTaskID(taskID); err != nil {
		return false, err
	}
	return store.WorkspaceRegistryEntryExistsContext(ctx, inventory.TaskName(taskID))
}

// readRequest checks the request's canonical bytes in the caller's transaction mode.
func readRequest(ctx context.Context, control *taskdir.ControlDir, reading taskdir.ControlReading) (registrationcontract.ResourceRequest, error) {
	return wrecord.ReadValue(ctx, control, reading, func(tx *taskdir.ControlTransaction) (registrationcontract.ResourceRequest, error) {
		var request registrationcontract.ResourceRequest
		if err := tx.Read(requestbinding.Name, &request); err != nil {
			return request, wrecord.ClassifyRead(err)
		}
		return request, tx.Verify(requestbinding.Name, request)
	})
}
