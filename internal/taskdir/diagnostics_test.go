package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

// unsafeModeBarrier makes one directory's real mode unsafe just before its
// durability barrier and lets the barrier run, so the barrier's own reopen
// meets unsafe metadata.
type unsafeModeBarrier struct {
	faultfixture.BaseFaultInjector
	directory string
	// postLinkOnly leaves the directory barriers of its creation alone.
	postLinkOnly bool
	changed      bool
}

// Make the directory unsafe after the link, before the real unlink and
// barrier reopens. Neither cleanup nor a subsequent read can decide a class.
type unsafeCleanup struct{ unsafeModeBarrier }

func (f *unsafeCleanup) OnCleanupDestination(destination, _ string) error {
	return f.loosen(filepath.Dir(destination))
}

func TestFailedPublicationKeepsCleanupWithoutCompetingVerdict(t *testing.T) {
	for _, kind := range []string{"control", "transaction", "connector", "batch"} {
		t.Run(kind, func(t *testing.T) {
			s, d := controlfixture.Open(t, InitStore)
			record := controlfixture.Record{Request: "candidate"}
			data, err := controlrecord.MarshalCanonical(record)
			testassert.Must(t, err)
			publish := func() error {
				switch kind {
				case "transaction":
					return d.WithLock(t.Context(), func(tx *ControlTransaction) error {
						_, putErr := tx.Put("request.json", record)
						return putErr
					})
				case "connector":
					testassert.Must(t, s.maintLock.LockSH(t.Context()))
					writeErr := s.commitConnectorRecordContext(t.Context(), d.dir, "request.json", data)
					return errors.Join(writeErr, s.maintLock.Unlock())
				case "batch":
					cleanup, writeErr := s.publishIndependentRecordsContext(t.Context(), d.dir,
						[]independentRecord{{name: "request.json", data: data}})
					return errors.Join(cleanup, writeErr)
				default:
					_, putErr := d.Put("request.json", record)
					return putErr
				}
			}
			fault := &unsafeCleanup{unsafeModeBarrier{directory: d.dir}}
			s.SetFaultInjector(fault)
			err = publish()
			s.SetFaultInjector(nil)
			testassert.Must(t, os.Chmod(d.dir, 0o700))
			if !fault.changed || !errors.Is(err, task.ErrStageCleanup) {
				t.Fatalf("lost failed stage cleanup: %v", err)
			}
			requireBarrierDiagnostic(t, kind, err)
			testassert.Must(t, d.verifyCanonicalRecord("request.json", data))
		})
	}
}

func TestControlPutWinnerKeepsMaintenanceUnlockFailure(t *testing.T) {
	s, d := controlfixture.Open(t, InitStore)
	record := controlfixture.Record{Request: "candidate"}
	_, err := d.Put("request.json", record)
	testassert.Must(t, err)
	fault := errors.New("maintenance lease retained")
	s.SetFaultInjector(&lifetimeOwnerReleaseFault{failPath: ".maintenance.lock", failures: []error{fault}})
	t.Cleanup(func() {
		s.SetFaultInjector(nil)
		testassert.Must(t, s.maintLock.Unlock())
	})
	created, err := d.Put("request.json", record)
	if created || !errors.Is(err, fault) {
		t.Fatalf("matching winner suppressed unlock failure: created=%v err=%v", created, err)
	}
}

type collisionBeforeLink struct{ faultfixture.BaseFaultInjector }

func (*collisionBeforeLink) OnStageWrite(_ string, _ []byte) (int, error) {
	return 0, errors.Join(os.ErrExist, os.ErrPermission)
}

func TestControlPutOnlyResolvesALinkCollision(t *testing.T) {
	s, d := controlfixture.Open(t, InitStore)
	record := controlfixture.Record{Request: "candidate"}
	_, err := d.Put("request.json", record)
	testassert.Must(t, err)
	s.SetFaultInjector(&collisionBeforeLink{})
	created, err := d.Put("request.json", record)
	s.SetFaultInjector(nil)
	if created || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("matching record hid an independent stage failure: created=%v err=%v", created, err)
	}
	s.SetFaultInjector(stagefixture.Track("", "cleanup-barrier"))
	created, err = d.Put("request.json", record)
	s.SetFaultInjector(nil)
	if created || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("lost collision barrier failure: created=%v err=%v", created, err)
	}
	created, err = d.Put("request.json", record)
	if created || err != nil {
		t.Fatalf("failed to recover existing winner: created=%v err=%v", created, err)
	}
}

func (f *unsafeModeBarrier) loosen(path string) error {
	if path == f.directory && !f.changed {
		f.changed = true
		return os.Chmod(path, 0o755)
	}
	return nil
}

func (f *unsafeModeBarrier) OnDirBarrier(path string) error {
	if f.postLinkOnly {
		return nil
	}
	return f.loosen(path)
}

func (f *unsafeModeBarrier) OnPostLinkDirBarrier(path string) error {
	return f.loosen(filepath.Dir(path))
}

// A barrier whose reopen meets unsafe directory metadata failed as a proof:
// the records it covers were valid, so it reports uncertain durability with
// the metadata as a diagnostic, never an evidence fault beside it. Once the
// mode is restored, the same read is proven.
func TestBarrierUnsafeMetadataIsADiagnosticBesideUncertainty(t *testing.T) {
	t.Run("control proof", func(t *testing.T) {
		s, d := controlfixture.Open(t, InitStore)
		record := controlfixture.Record{Request: "read"}
		_, err := d.Put("read.json", record)
		testassert.Must(t, err)
		read := func() error {
			return d.WithLock(t.Context(), func(tx *ControlTransaction) error {
				var saved controlfixture.Record
				return tx.Read("read.json", &saved)
			})
		}
		s.SetFaultInjector(&unsafeModeBarrier{directory: d.dir})
		err = read()
		s.SetFaultInjector(nil)
		requireBarrierDiagnostic(t, "control proof", err)
		testassert.Must(t, os.Chmod(d.dir, 0o700))
		testassert.Must(t, read())
	})
	t.Run("record acknowledgement", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
		submitfixture.Submit[*SubmissionPermit](t, td)
		different := submitfixture.Receipt(t, td)
		different.NumericTaskID++
		s.SetFaultInjector(&unsafeModeBarrier{directory: td.Dir})
		err := td.RecordSupervisorReceipt(different)
		s.SetFaultInjector(nil)
		requireBarrierDiagnostic(t, "record acknowledgement", err)
		testassert.Must(t, os.Chmod(td.Dir, 0o700))
		if err = td.RecordSupervisorReceipt(different); !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("receipt mismatch after the mode is restored = %v, want an identity mismatch", err)
		}
	})
}

func requireBarrierDiagnostic(t *testing.T, label string, err error) {
	t.Helper()
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("%s over unsafe barrier metadata = %v, want uncertain durability", label, err)
	}
	prooffixture.RequireNoClass(t, label, err)
}

// Every barrier that reports uncertain durability reports unsafe metadata its
// reopen meets only as a diagnostic: the create-once and batch post-link
// barriers, the connector evidence barrier and the root context barriers.
func TestEveryUncertainBarrierKeepsUnsafeMetadataADiagnostic(t *testing.T) {
	t.Run("post-link record", func(t *testing.T) {
		s, d := controlfixture.Open(t, InitStore)
		s.SetFaultInjector(&unsafeModeBarrier{directory: d.dir})
		_, err := d.Put("record.json", controlfixture.Record{Request: "record"})
		s.SetFaultInjector(nil)
		requireBarrierDiagnostic(t, "post-link record", err)
		testassert.Must(t, os.Chmod(d.dir, 0o700))
		_, err = d.Put("record.json", controlfixture.Record{Request: "record"})
		testassert.Must(t, err)
	})
	t.Run("post-link batch", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		req, meta, brief := taskfixture.Input(t, s.RootID)
		s.SetFaultInjector(&unsafeModeBarrier{directory: filepath.Join(s.Root, "tasks", req.TaskID), postLinkOnly: true})
		_, err := s.CreateTask(req.TaskID, req, brief, meta)
		s.SetFaultInjector(nil)
		requireBarrierDiagnostic(t, "post-link batch", err)
		testassert.Must(t, os.Chmod(filepath.Join(s.Root, "tasks", req.TaskID), 0o700))
		td, err := s.CreateTask(req.TaskID, req, brief, meta)
		testassert.Must(t, err)
		testassert.Must(t, td.Close())
	})
	t.Run("connector evidence", func(t *testing.T) {
		s, td := memoTask(t, lifetimeclosure.LifetimeClosureRegisteredNative)
		s.SetFaultInjector(&unsafeConnectorBarrier{directory: td.Dir})
		_, err := s.ProveTaskExecutionClosureWithoutMemoContext(t.Context(), td.TaskID)
		s.SetFaultInjector(nil)
		requireBarrierDiagnostic(t, "connector evidence", err)
		testassert.Must(t, os.Chmod(td.Dir, 0o700))
		_, err = s.ProveTaskExecutionClosureWithoutMemoContext(t.Context(), td.TaskID)
		testassert.Must(t, err)
	})
	t.Run("root context", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		origin, token := rootContextOrigin(t, s)
		prepared, err := rootContextReader(t, s).PrepareRootContextReconciliation(t.Context(), token, origin)
		testassert.Must(t, err)
		confirm := func() error {
			_, confirmErr := s.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, rootContextGate(t, s))
			return confirmErr
		}
		// The replacement commits but its barrier fails, so the retry finds
		// the record already reconciled and barriers it again.
		s.SetFaultInjector(&rootContextReplacementFault{barrier: errors.New("injected root context barrier failure")})
		err = confirm()
		s.SetFaultInjector(nil)
		if !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("root replacement over a failed barrier = %v, want uncertain durability", err)
		}
		s.SetFaultInjector(&unsafeRootContextBarrier{root: s.Root})
		err = confirm()
		s.SetFaultInjector(nil)
		requireBarrierDiagnostic(t, "reconciled root context", err)
		testassert.Must(t, os.Chmod(s.Root, 0o700))
		testassert.Must(t, confirm())
	})
}

// unsafeConnectorBarrier loosens one directory's real mode at the connector
// evidence barrier and lets the barrier run.
type unsafeConnectorBarrier struct {
	faultfixture.BaseFaultInjector
	directory string
}

func (f *unsafeConnectorBarrier) OnConnectorVerificationBarrier(path string) error {
	if path == f.directory {
		return os.Chmod(path, 0o755)
	}
	return nil
}

// unsafeRootContextBarrier loosens the store root's real mode at the root
// context record barrier and lets the barrier run.
type unsafeRootContextBarrier struct {
	faultfixture.BaseFaultInjector
	root string
}

func (f *unsafeRootContextBarrier) OnBeforeRootContextRename(string, string) error { return nil }
func (f *unsafeRootContextBarrier) OnAfterRootContextRename(string) error          { return nil }
func (f *unsafeRootContextBarrier) OnRootContextBarrier(string) error {
	return os.Chmod(f.root, 0o755)
}
