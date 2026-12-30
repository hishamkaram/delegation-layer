package taskdir

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/payloadfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/sealbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/streamread"

	"golang.org/x/sys/unix"
)

func (td *TaskDir) ownedRunner() (*leaseState, error) {
	td.mu.Lock()
	defer td.mu.Unlock()
	if td.closed || td.runnerLease == nil || td.runnerLease.state == nil {
		return nil, task.ErrInvalidPermit
	}
	state := td.runnerLease.state
	state.mu.Lock()
	if state.released || state.permit == nil || !state.permit.consumed {
		state.mu.Unlock()
		return nil, task.ErrInvalidPermit
	}
	return state, nil // caller unlocks
}

func (td *TaskDir) RecordStarted(diagnosticNanos int64) error {
	return td.RecordStartedWithIdentity(diagnosticNanos, launchstamp.ProviderRuntimeIdentity{})
}

// RecordStartedWithIdentity records the provider identity selected by the
// final preflight. The optional fields make a runtime upgrade auditable while
// retaining compatibility with older fixture and task records.
func (td *TaskDir) RecordStartedWithIdentity(diagnosticNanos int64, identity launchstamp.ProviderRuntimeIdentity) error {
	state, err := td.ownedRunner()
	if err != nil {
		return err
	}
	defer state.mu.Unlock()
	if state.sealed {
		return task.ErrEvidenceFault
	}
	_, _, spec, meta, err := td.loadAndValidatePreparedSet()
	if err != nil {
		return err
	}
	rec := startedrecord.ProviderStartedRecord{SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID, SpecSHA256: spec, MetaSHA256: meta, StartedAt: persisttime.Timestamp(), DiagnosticNanos: diagnosticNanos, ProviderExecutable: identity.Executable, ProviderVersion: identity.Version, ProviderSHA256: identity.SHA256}
	if err = startedrecord.ValidateProviderStartedRecord(&rec); err != nil {
		return err
	}
	return td.commitRecord("provider.started.json", rec)
}

type rawWriter struct {
	mu       sync.Mutex
	file     *os.File
	state    *leaseState
	injector FaultInjector
	closed   bool
	failed   error
}

func (w *rawWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	if w.injector != nil {
		if err := w.injector.OnRawWrite(w.file.Name()); err != nil {
			w.failed = errors.Join(w.failed, err)
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	w.failed = errors.Join(w.failed, err)
	return n, err
}

func (w *rawWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return w.failed
	}
	w.closed = true
	err := w.finish()
	w.failed = errors.Join(w.failed, err, w.file.Close())
	w.state.mu.Lock()
	w.state.activeWriters--
	w.state.poisoned = errors.Join(w.state.poisoned, w.failed)
	w.state.mu.Unlock()
	return w.failed
}

func (w *rawWriter) finish() error {
	if w.injector != nil {
		if err := w.injector.OnRawBarrier(w.file.Name()); err != nil {
			return err
		}
	}
	if err := diskbarrier.BarrierFile(w.file); err != nil {
		return err
	}
	if w.injector != nil {
		return w.injector.OnRawClose(w.file.Name())
	}
	return nil
}

// OpenRawWriter is only available to a consumed live Start permit. It never
// truncates old bytes; any write/flush/close failure permanently prevents sealing.
func (td *TaskDir) OpenRawWriter(name string) (io.WriteCloser, error) {
	return td.openRawWriter(name)
}

func (td *TaskDir) openRawWriter(name string) (*rawWriter, error) {
	if name != "stdout" && name != "stderr" {
		return nil, task.ErrEvidenceFault
	}
	state, err := td.ownedRunner()
	if err != nil {
		return nil, err
	}
	defer state.mu.Unlock()
	if state.sealed || state.poisoned != nil {
		return nil, task.ErrEvidenceFault
	}
	f, err := td.store.openFile(filepath.Join(td.Dir, "raw", name), unix.O_WRONLY|unix.O_APPEND)
	if err != nil {
		return nil, err
	}
	state.activeWriters++
	return &rawWriter{file: f, state: state, injector: td.store.faultInjector}, nil
}

func (td *TaskDir) WriteRawFrom(stdout, stderr io.Reader) error {
	for _, stream := range []struct {
		name   string
		reader io.Reader
	}{{"stdout", stdout}, {"stderr", stderr}} {
		if stream.reader == nil {
			continue
		}
		w, err := td.openRawWriter(stream.name)
		if err != nil {
			return err
		}
		_, err = io.Copy(w, stream.reader)
		w.mu.Lock()
		w.failed = errors.Join(w.failed, err)
		w.mu.Unlock()
		err = w.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (td *TaskDir) WriteRawFiles(stdout, stderr string) error {
	return td.WriteRawFrom(strings.NewReader(stdout), strings.NewReader(stderr))
}

func (s *Store) fileDigestContext(ctx context.Context, path string) (string, int64, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	f, err := s.openFile(path, unix.O_RDONLY)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	n, err := io.Copy(h, streamread.New(ctx, f))
	err = errors.Join(err, f.Close(), ctx.Err())
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func (td *TaskDir) rawManifest() ([]rawmanifest.RawManifestEntry, string, error) {
	return td.rawManifestContext(context.Background())
}

func (td *TaskDir) rawManifestContext(ctx context.Context) ([]rawmanifest.RawManifestEntry, string, error) {
	names, err := td.admittedRawNames()
	if err != nil {
		return nil, "", err
	}
	slices.Sort(names)
	manifest := make([]rawmanifest.RawManifestEntry, 0, len(names))
	for _, name := range names {
		path := "raw/" + name
		digest, size, digestErr := td.store.fileDigestContext(ctx, filepath.Join(td.Dir, path))
		if digestErr != nil {
			return nil, "", digestErr
		}
		manifest = append(manifest, rawmanifest.RawManifestEntry{Path: path, Size: size, SHA256: digest})
	}
	data, err := controlrecord.MarshalCanonical(manifest)
	if err != nil {
		return nil, "", err
	}
	return manifest, taskdigest.ComputeSHA256(data), nil
}

func (td *TaskDir) Seal(invocation string, exitCode int, exitErr string, predicate predicateref.PredicateRef) (*exitrecord.ProviderExitRecord, error) {
	return td.SealWithIdentity(invocation, exitCode, exitErr, predicate, launchstamp.ProviderRuntimeIdentity{})
}

// SealWithIdentity includes the provider runtime selected at the final launch
// boundary in the immutable terminal evidence.
func (td *TaskDir) SealWithIdentity(invocation string, exitCode int, exitErr string, predicate predicateref.PredicateRef, identity launchstamp.ProviderRuntimeIdentity) (*exitrecord.ProviderExitRecord, error) {
	state, err := td.ownedRunner()
	if err != nil {
		return nil, err
	}
	defer state.mu.Unlock()
	if state.hasUnsettledExecution() {
		return nil, fmt.Errorf("%w: active or failed raw capture", task.ErrEvidenceFault)
	}
	_, meta, specHash, metaHash, err := td.loadAndValidatePreparedSet()
	if err != nil {
		return nil, err
	}
	if len(meta.OutputArtifacts) > 0 && !state.artifactsImported {
		return nil, fmt.Errorf("%w: output artifacts were not imported", task.ErrEvidenceFault)
	}
	if !predicate.Equal(meta.Predicate) {
		return nil, task.ErrIncompatiblePredicate
	}
	existing, err := td.readSeal(predicate, specHash, metaHash)
	if err == nil {
		state.sealed = true
		if err = td.acknowledgeRecord("provider.exit"); err != nil {
			return nil, err
		}
		return existing, nil
	}
	if !prooferr.DecisionIs(err, task.ErrNoSeal) {
		return nil, err
	}
	if err = td.barrierRaw(); err != nil {
		return nil, err
	}
	manifest, digest, err := td.rawManifest()
	if err != nil {
		return nil, err
	}
	rec := exitrecord.ProviderExitRecord{SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID, SpecSHA256: specHash, MetaSHA256: metaHash, InvocationState: invocation, ExitCode: exitCode, Error: exitErr, Predicate: predicate, RawManifest: manifest, ManifestSHA256: digest, ClosedAt: persisttime.Timestamp(), ProviderExecutable: identity.Executable, ProviderVersion: identity.Version, ProviderSHA256: identity.SHA256}
	if err = exitrecord.ValidateProviderExitRecord(&rec); err != nil {
		return nil, err
	}
	// Prevent any later writer even when seal publication becomes uncertain.
	state.sealed = true
	if err = td.commitRecord("provider.exit", rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (td *TaskDir) barrierRaw() error {
	inj := td.store.faultInjector
	names, err := td.admittedRawNames()
	if err != nil {
		return err
	}
	for _, name := range names {
		path := filepath.Join(td.Dir, "raw", name)
		f, err := td.store.openFile(path, unix.O_RDONLY)
		if err != nil {
			return err
		}
		if inj != nil {
			if err = inj.OnRawBarrier(path); err != nil {
				return errors.Join(err, f.Close())
			}
		}
		err = errors.Join(diskbarrier.BarrierFile(f), f.Close())
		if err != nil {
			return err
		}
	}
	dir := filepath.Join(td.Dir, "raw")
	if inj != nil {
		if err := inj.OnRawDirBarrier(dir); err != nil {
			return err
		}
	}
	return td.store.barrierDir(dir)
}

func (td *TaskDir) readSeal(predicate predicateref.PredicateRef, spec, meta string) (*exitrecord.ProviderExitRecord, error) {
	return td.readSealForDecision(context.Background(), predicate, spec, meta, ProveControlReads)
}

func (td *TaskDir) readSealContext(ctx context.Context, predicate predicateref.PredicateRef, spec, meta string) (*exitrecord.ProviderExitRecord, error) {
	return td.readSealForDecision(ctx, predicate, spec, meta, ObserveControlReads)
}

// Classify after the proof decision. An unavailable seal and a missing
// dependency of a read seal can both surface as an evidence fault, but
// only the latter depends on bytes we must prove.
func (td *TaskDir) readSealForDecision(ctx context.Context, predicate predicateref.PredicateRef, spec, meta string, onRefusal ControlReading) (*exitrecord.ProviderExitRecord, error) {
	seal, err := td.readSealMetadata(ctx, predicate, spec, meta)
	if err == nil {
		err = td.validateSealedFilesContext(ctx, seal)
	}
	return td.classifySeal(seal, err, onRefusal)
}

// reportSealContext is readSealContext for a report of current state. It
// accepts the recorded output sizes instead of reading the output again.
func (td *TaskDir) reportSealContext(ctx context.Context, predicate predicateref.PredicateRef, spec, meta string) (*exitrecord.ProviderExitRecord, error) {
	seal, err := td.readSealMetadata(ctx, predicate, spec, meta)
	if err == nil && !td.sealedSizesMatch(seal.RawManifest) {
		err = td.validateSealedFilesContext(ctx, seal)
	}
	return td.classifySeal(seal, err, ObserveControlReads)
}

func (td *TaskDir) classifySeal(seal *exitrecord.ProviderExitRecord, err error, onRefusal ControlReading) (*exitrecord.ProviderExitRecord, error) {
	if err == nil {
		return seal, nil
	}
	if prooferr.ContextInterruptionOnly(err) || prooferr.DecisionIs(err, task.ErrNoSeal) {
		return nil, err
	}
	return nil, prooferr.Classify(task.ErrEvidenceFault, td.publicationRefusal(onRefusal, err))
}

// readSealMetadata validates the seal's expected identities without
// reading captured bytes. It grants observation, never publication authority.
func (td *TaskDir) readSealMetadata(ctx context.Context, predicate predicateref.PredicateRef, spec, meta string) (*exitrecord.ProviderExitRecord, error) {
	var seal exitrecord.ProviderExitRecord
	if err := td.store.readRecordContext(ctx, filepath.Join(td.Dir, "provider.exit"), &seal); err != nil {
		if task.RecordAbsent(err) {
			return nil, task.ErrNoSeal
		}
		return nil, err
	}
	if err := sealbinding.Validate(&seal, td.store.RootID, td.TaskID, predicate, spec, meta); err != nil {
		return nil, err
	}
	startExists, err := td.store.exists(filepath.Join(td.Dir, "provider.start"))
	if err != nil {
		return nil, recordfault.Open(err)
	}
	if !startExists {
		return nil, task.ErrEvidenceFault
	}
	if err := td.validateManifestDeclarations(seal.RawManifest); err != nil {
		return nil, err
	}
	return &seal, nil
}

func (td *TaskDir) validateSealedFilesContext(ctx context.Context, seal *exitrecord.ProviderExitRecord) error {
	if err := td.validateManifestDeclarations(seal.RawManifest); err != nil {
		return err
	}
	for _, entry := range seal.RawManifest {
		digest, size, e := td.store.fileDigestContext(ctx, filepath.Join(td.Dir, entry.Path))
		if e != nil {
			return payloadfault.Dependency(e)
		}
		if digest != entry.SHA256 || size != entry.Size {
			return task.ErrEvidenceFault
		}
	}
	return nil
}

// OpenRawObserverReader is a runner-owned read capability for captured stdout.
// The caller must close it after the observer completes and before publication.
func (td *TaskDir) OpenRawObserverReader() (*os.File, error) {
	state, err := td.ownedRunner()
	if err != nil {
		return nil, err
	}
	defer state.mu.Unlock()
	if state.sealed || state.poisoned != nil {
		return nil, task.ErrEvidenceFault
	}
	return td.store.openFile(filepath.Join(td.Dir, "raw", "stdout"), os.O_RDONLY)
}
