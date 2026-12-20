package taskdir

import (
	"context"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

// LogDescriptors is observation-only and does not acquire an execution permit.
// A seal or validated terminal winner supplies final raw identities. Otherwise
// each regular raw file is only reported as an available, potentially live path.
func (td *TaskDir) LogDescriptors() ([]logdescriptor.LogDescriptor, error) {
	return td.LogDescriptorsContext(context.Background())
}

func (td *TaskDir) LogDescriptorsContext(ctx context.Context) ([]logdescriptor.LogDescriptor, error) {
	inspection, err := td.InspectContext(ctx)
	if err != nil {
		return nil, err
	}
	if inspection.SealExists || inspection.Outcome != nil {
		manifest, err := td.descriptorManifestContext(ctx, inspection)
		if err != nil {
			return nil, err
		}
		return logdescriptor.Sealed(td.Dir, manifest), nil
	}
	descriptors := make([]logdescriptor.LogDescriptor, 0, 2)
	for _, name := range []string{"stderr", "stdout"} {
		path := filepath.Join(td.Dir, "raw", name)
		file, err := td.store.openFile(path, os.O_RDONLY)
		if err != nil && !task.RecordAbsent(err) {
			return nil, err
		}
		descriptor := logdescriptor.LogDescriptor{Path: path, Available: err == nil}
		if file != nil {
			if err = file.Close(); err != nil {
				return nil, err
			}
		}
		descriptors = append(descriptors, descriptor)
	}
	return descriptors, nil
}

func (td *TaskDir) descriptorManifestContext(ctx context.Context, inspection *taskfacts.TaskInspection) ([]rawmanifest.RawManifestEntry, error) {
	if inspection.Outcome != nil {
		manifest, digest, err := td.rawManifestContext(ctx)
		if err != nil {
			return nil, err
		}
		if digest != inspection.Outcome.EvidenceSHA256 {
			return nil, task.ErrEvidenceFault
		}
		return manifest, nil
	}
	_, meta, specHash, metaHash, err := td.PreparedIdentity()
	if err != nil {
		return nil, err
	}
	seal, err := td.readSealContext(ctx, meta.Predicate, specHash, metaHash)
	if err != nil {
		return nil, err
	}
	return seal.RawManifest, nil
}

// ReadTaskLogDescriptors observes raw stream availability and expected seal
// metadata. It does not validate captured bytes or terminal publication.
func (r *ReadOnlyStore) ReadTaskLogDescriptors(ctx context.Context, id string) (_ []logdescriptor.LogDescriptor, resultErr error) {
	defer r.classifyTaskRead(ctx, id, &resultErr)
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return nil, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	td := &TaskDir{store: r.store, TaskID: id, Dir: filepath.Join(r.store.Root, "tasks", id)}
	return td.logObservationDescriptors(ctx)
}

func (td *TaskDir) logObservationDescriptors(ctx context.Context) ([]logdescriptor.LogDescriptor, error) {
	_, meta, specHash, metaHash, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return nil, err
	}
	seal, err := td.readSealMetadata(ctx, meta.Predicate, specHash, metaHash)
	if err != nil && !prooferr.DecisionIs(err, task.ErrNoSeal) {
		return nil, err
	}
	var descriptors []logdescriptor.LogDescriptor
	for _, name := range []string{"stderr", "stdout"} {
		descriptor, observeErr := td.observeLogDescriptor(name, seal)
		if observeErr != nil {
			return nil, observeErr
		}
		descriptors = append(descriptors, descriptor)
	}
	return descriptors, ctx.Err()
}

func (td *TaskDir) observeLogDescriptor(name string, seal *exitrecord.ProviderExitRecord) (logdescriptor.LogDescriptor, error) {
	descriptor := logdescriptor.Stream(td.Dir, name, seal)
	file, err := td.store.openFile(descriptor.Path, os.O_RDONLY)
	if err != nil && !task.RecordAbsent(err) {
		return descriptor, err
	}
	descriptor.Available = err == nil
	if file != nil {
		return descriptor, file.Close()
	}
	return descriptor, nil
}
