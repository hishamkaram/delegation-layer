package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/observationindex"
)

// ReadRemoteRecord reads only a named, bounded journal record, without creating
// locks or directories. capture selects the destination capture receipt owner.
func (r *ReadOnlyStore) ReadRemoteRecord(ctx context.Context, id string, origin, capture bool, name string, value any) error {
	data, err := r.remoteRecordBytes(ctx, id, origin, capture, name)
	if err != nil {
		return err
	}
	return controlrecord.DecodeStrict(data, value)
}

// ReadCanonicalRemoteRecord is for immutable records whose owner requires
// canonical serialization as well as a valid decoded value.
func (r *ReadOnlyStore) ReadCanonicalRemoteRecord(ctx context.Context, id string, origin, capture bool, name string, value any) error {
	data, err := r.remoteRecordBytes(ctx, id, origin, capture, name)
	if err != nil {
		return err
	}
	if err = controlrecord.DecodeStrict(data, value); err != nil {
		return err
	}
	canonical, err := controlrecord.MarshalCanonical(value)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, canonical) {
		return task.ErrEvidenceFault
	}
	return nil
}

func (r *ReadOnlyStore) remoteRecordBytes(ctx context.Context, id string, origin, capture bool, name string) ([]byte, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return nil, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	if err := recordcodec.ValidateName(name); err != nil {
		return nil, err
	}
	family := "remote-inputs"
	if origin {
		family = "remote-refs"
	}
	if capture {
		if origin {
			return nil, fmt.Errorf("origin has no capture journal")
		}
		family = "remote-captures"
	}
	data, err := r.store.readBytes(filepath.Join(r.store.Root, family, id, name), controlrecord.MaxControlRecordSize)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func (r *ReadOnlyStore) RemoteRecordNames(ctx context.Context, id string, origin bool) (names []string, resultErr error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return nil, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	family := "remote-inputs"
	if origin {
		family = "remote-refs"
	}
	f, err := r.store.openDir(filepath.Join(r.store.Root, family, id))
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, f.Close()) }()
	for {
		if err = ctx.Err(); err != nil {
			return names, err
		}
		entries, e := f.ReadDir(100)
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			if err = recordcodec.ValidateName(entry.Name()); err != nil {
				return names, err
			}
			names = append(names, entry.Name())
		}
		if errors.Is(e, io.EOF) {
			return names, nil
		}
		if e != nil {
			return names, e
		}
	}
}

// ReadRemoteIntentBytes reads only the bounded committed origin intent. It
// creates no locks, probes, directories or observation records.
func (r *ReadOnlyStore) ReadRemoteIntentBytes(ctx context.Context, id string) ([]byte, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return nil, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	return r.store.readBytes(filepath.Join(r.store.Root, "remote-refs", id, "intent.json"), controlrecord.MaxControlRecordSize)
}

// RemoteReferenceExists is the Store's answer for a passive reader.
func (r *ReadOnlyStore) RemoteReferenceExists(id string) (bool, error) {
	return r.store.RemoteReferenceExists(id)
}

// RemoteReferenceIDs passively lists a bounded page of origin references.
func (r *ReadOnlyStore) RemoteReferenceIDs(ctx context.Context, after string) (ids []string, next string, resultErr error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return nil, "", err
	}
	directory, err := r.store.rootHandle.Open("remote-refs")
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	for {
		entries, readErr := directory.ReadDir(100)
		for _, entry := range entries {
			if recordid.ValidateTaskID(entry.Name()) == nil && entry.Name() > after {
				ids = append(ids, entry.Name())
			}
		}
		sort.Strings(ids)
		if len(ids) > 101 {
			ids = ids[:101]
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, "", readErr
		}
		if err = ctx.Err(); err != nil {
			return nil, "", err
		}
	}
	sort.Strings(ids)
	if len(ids) > 100 {
		ids = ids[:100]
		next = ids[len(ids)-1]
	}
	return ids, next, nil
}

// RemoteIndexObservationNames retains at most the two newest cache generations
// while streaming existing names. It never opens a writable Reference or takes
// a control lock. Callers must validate the actual observation records and may
// encounter a concurrent cache-pruning absence.
func (r *ReadOnlyStore) RemoteIndexObservationNames(ctx context.Context, id string) (names []string, resultErr error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return nil, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	directory, err := r.store.openDir(filepath.Join(r.store.Root, "remote-refs", id))
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	for {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		entries, readErr := directory.Readdirnames(100)
		for _, name := range entries {
			names, err = observationindex.Retain(names, name)
			if err != nil {
				return nil, err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return observationindex.NewestFirst(names), nil
		}
		if readErr != nil {
			return nil, readErr
		}
	}
}
