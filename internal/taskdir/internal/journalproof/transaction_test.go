package journalproof_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

// However many records a transaction verifies, it proves them with one
// barrier of the directory and of its entry, issued after those reads.
func TestControlTransactionProvesAllVerifiedRecordsWithOneBarrier(t *testing.T) {
	s, d := controlfixture.Open(t, taskdir.InitStore)
	names := []string{"first.json", "second.json", "third.json"}
	for _, name := range names {
		_, err := d.Put(name, controlfixture.Record{Request: name})
		testassert.Must(t, err)
	}
	fault := &prooffixture.VerificationFault{}
	s.SetFaultInjector(fault)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	testassert.Must(t, d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		for _, name := range names {
			if err := tx.Verify(name, controlfixture.Record{Request: name}); err != nil {
				return err
			}
			if len(fault.Barriers) != 0 {
				t.Errorf("barriers after verifying %s = %v, want none before the reads end", name, fault.Barriers)
			}
		}
		return nil
	}))
	prooffixture.AssertEvents(t, fault, []string{"directory:" + controlfixture.GroupPath(s.Root), "parent:" + filepath.Dir(controlfixture.GroupPath(s.Root))})
}

// A write never follows from a verified record that could not be proven: the
// failed proof refuses the write, and a later retry both proves and writes.
func TestControlTransactionProvesVerifiedRecordsBeforeWriting(t *testing.T) {
	for _, barrier := range []string{"directory", "parent"} {
		t.Run(barrier, func(t *testing.T) {
			s, d := controlfixture.Open(t, taskdir.InitStore)
			witness := controlfixture.Record{Request: "witness"}
			_, err := d.Put("witness.json", witness)
			testassert.Must(t, err)
			dependent := controlfixture.Record{Request: "dependent"}
			write := func() (created bool, err error) {
				err = d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
					if verifyErr := tx.Verify("witness.json", witness); verifyErr != nil {
						return verifyErr
					}
					var putErr error
					created, putErr = tx.Put("dependent.json", dependent)
					return putErr
				})
				return created, err
			}

			s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: barrier, Failure: errors.New("injected barrier failure")})
			created, err := write()
			s.SetFaultInjector(nil)
			if created || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("write over an unproven witness = created %v, %v; want uncertain durability, not an evidence fault", created, err)
			}
			if _, statErr := os.Lstat(filepath.Join(controlfixture.GroupPath(s.Root), "dependent.json")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("dependent record exists after a failed proof: %v", statErr)
			}

			created, err = write()
			if !created || err != nil {
				t.Fatalf("retry after the barrier recovered = created %v, %v; want a fresh record", created, err)
			}
		})
	}
}

// A failed final proof releases only itself and the faults the transaction
// marked independent: a refusal, a nested verdict, an enclosing join and a
// mark made by another transaction are withheld, and the proof failure is
// returned once even when the callback already returned it.
func TestControlTransactionFailedProofReleasesOnlyMarkedFaults(t *testing.T) {
	s, d := controlfixture.Open(t, taskdir.InitStore)
	record := controlfixture.Record{Request: "group-binding"}
	_, err := d.Put("request.json", record)
	testassert.Must(t, err)
	_, other := controlfixture.Open(t, taskdir.InitStore)
	refusal := errors.New("refused on the verified record")
	nested := errors.New("nested verdict")
	conflict := errors.New("conflict decided in the callback")
	readFault := errors.New("independent read fault")
	cleanupFault := errors.New("independent cleanup fault")
	foreign := errors.New("fault marked by another transaction")
	refusedBeside := errors.New("verdict refused beside a marked fault")
	refusalFault := errors.New("independent fault passed through Refuse")
	s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	testassert.Must(t, other.WithLock(t.Context(), func(otherTx *taskdir.ControlTransaction) error {
		err = d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
			if verifyErr := tx.Verify("request.json", record); verifyErr != nil {
				return verifyErr
			}
			refused := tx.Refuse(conflict)
			if !errors.Is(refused, prooferr.ErrUncertainDurability) || errors.Is(refused, conflict) {
				t.Errorf("immediate refusal over a failed proof = %v; want uncertain durability, not the conflict", refused)
			}
			refusedWithFault := tx.Refuse(errors.Join(refusedBeside, tx.Independent(refusalFault)))
			if !errors.Is(refusedWithFault, prooferr.ErrUncertainDurability) || !errors.Is(refusedWithFault, refusalFault) || errors.Is(refusedWithFault, refusedBeside) {
				t.Errorf("immediate refusal beside a marked fault = %v; want uncertain durability and the marked fault, not the verdict", refusedWithFault)
			}
			return errors.Join(
				refusal,
				refused,
				refusedWithFault,
				tx.Independent(readFault),
				fmt.Errorf("enclosing: %w", errors.Join(nested, tx.Independent(cleanupFault))),
				otherTx.Independent(foreign),
			)
		})
		return nil
	}))
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, readFault) || !errors.Is(err, cleanupFault) || !errors.Is(err, refusalFault) {
		t.Fatalf("failed proof = %v; want uncertain durability with every marked fault", err)
	}
	for _, withheld := range []error{refusal, nested, conflict, foreign, refusedBeside} {
		if errors.Is(err, withheld) {
			t.Fatalf("failed proof = %v; released unmarked %v", err, withheld)
		}
	}
	prooffixture.RequireNoClass(t, "callback result", err)
	if strings.Contains(err.Error(), "enclosing") {
		t.Fatalf("failed proof = %v; kept the enclosing join of a marked fault", err)
	}
	if count := strings.Count(err.Error(), "injected barrier failure"); count != 1 {
		t.Fatalf("failed proof = %v; proof failure released %d times, want once", err, count)
	}
}

// The transaction primitives mark their own I/O at its origin: a record whose
// bytes could not be read keeps its control fact and cause, and a put's
// stage cleanup fault survives a failed winner proof, while the verdicts
// decided beside them are withheld.
func TestControlPrimitivesKeepTheirOwnFaultsBesideAFailedProof(t *testing.T) {
	t.Run("unreadable record", func(t *testing.T) {
		s, d := controlfixture.Open(t, taskdir.InitStore)
		record := controlfixture.Record{Request: "read"}
		_, err := d.Put("read.json", record)
		testassert.Must(t, err)
		_, err = d.Put("unreadable.json", record)
		testassert.Must(t, err)
		unreadable := filepath.Join(controlfixture.GroupPath(s.Root), "unreadable.json")
		testassert.Must(t, os.Chmod(unreadable, 0))
		t.Cleanup(func() { testassert.Must(t, os.Chmod(unreadable, 0o600)) })
		verdict := errors.New("decided from the read record")
		s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
		t.Cleanup(func() { s.SetFaultInjector(nil) })
		err = d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
			var saved controlfixture.Record
			if readErr := tx.Read("read.json", &saved); readErr != nil {
				return readErr
			}
			return errors.Join(verdict, tx.Read("unreadable.json", &saved))
		})
		var fact *controlfact.ControlFactError
		if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, fs.ErrPermission) || !errors.As(err, &fact) || fact.Name != "unreadable.json" || errors.Is(err, verdict) {
			t.Fatalf("unreadable record beside a failed proof = %v; want uncertain durability and its read fact only", err)
		}
		prooffixture.RequireNoClass(t, "unreadable record", err)
	})
	t.Run("unreadable comparison", func(t *testing.T) {
		s, d := controlfixture.Open(t, taskdir.InitStore)
		record := controlfixture.Record{Request: "read"}
		_, err := d.Put("read.json", record)
		testassert.Must(t, err)
		_, err = d.Put("unreadable.json", record)
		testassert.Must(t, err)
		unreadable := filepath.Join(controlfixture.GroupPath(s.Root), "unreadable.json")
		testassert.Must(t, os.Chmod(unreadable, 0))
		t.Cleanup(func() { testassert.Must(t, os.Chmod(unreadable, 0o600)) })
		verify := func() error {
			return d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
				var saved controlfixture.Record
				if readErr := tx.Read("read.json", &saved); readErr != nil {
					return readErr
				}
				return tx.Verify("unreadable.json", record)
			})
		}
		s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
		err = verify()
		s.SetFaultInjector(nil)
		if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("unreadable comparison beside a failed proof = %v; want uncertain durability and its read fault", err)
		}
		prooffixture.RequireNoClass(t, "unreadable comparison", err)
		if err = verify(); !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, fs.ErrPermission) || errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("unreadable comparison over a proven read = %v; want the labelled read fault", err)
		}
	})
	t.Run("put cleanup", func(t *testing.T) {
		s, d := controlfixture.Open(t, taskdir.InitStore)
		record := controlfixture.Record{Request: "winner"}
		_, err := d.Put("winner.json", record)
		testassert.Must(t, err)
		cleanupErr := errors.New("injected cleanup failure")
		s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure"), CleanupErr: cleanupErr})
		t.Cleanup(func() { s.SetFaultInjector(nil) })
		err = d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
			_, putErr := tx.Put("winner.json", controlfixture.Record{Request: "candidate"})
			return putErr
		})
		if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, cleanupErr) {
			t.Fatalf("put over an unproven winner with a cleanup fault = %v; want uncertain durability and the cleanup fault only", err)
		}
		prooffixture.RequireNoClass(t, "put cleanup", err)
	})
}

// A comparison's own finding is no fault: a missing record, or one whose
// metadata is unsafe, is withheld beside a failed proof like any verdict.
func TestControlComparisonFindingsAreWithheldBesideAFailedProof(t *testing.T) {
	for name, arrange := range map[string]func(t *testing.T, path string){
		"missing comparison": func(t *testing.T, path string) { testassert.Must(t, os.Remove(path)) },
		"unsafe comparison":  func(t *testing.T, path string) { testassert.Must(t, os.Chmod(path, 0o644)) },
	} {
		t.Run(name, func(t *testing.T) {
			s, d := controlfixture.Open(t, taskdir.InitStore)
			record := controlfixture.Record{Request: "read"}
			_, err := d.Put("read.json", record)
			testassert.Must(t, err)
			_, err = d.Put("compared.json", record)
			testassert.Must(t, err)
			arrange(t, filepath.Join(controlfixture.GroupPath(s.Root), "compared.json"))
			s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
			t.Cleanup(func() { s.SetFaultInjector(nil) })
			err = d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
				var saved controlfixture.Record
				if readErr := tx.Read("read.json", &saved); readErr != nil {
					return readErr
				}
				return tx.Verify("compared.json", record)
			})
			if !errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("%s beside a failed proof = %v, want uncertain durability", name, err)
			}
			prooffixture.RequireNoClass(t, name, err)
		})
	}
}

// A refusal that rests only on a listing is released once the listing is
// proven; discovery that succeeds, absence and independent faults alone add
// no barrier.
func TestControlTransactionProvesAListingARefusalRestsOn(t *testing.T) {
	refusal := errors.New("refused on the listed names")
	independent := errors.New("independent fault")
	for _, tc := range []struct {
		name     string
		result   func(tx *taskdir.ControlTransaction) error
		want     error
		barriers bool
	}{
		{name: "refusal", result: func(*taskdir.ControlTransaction) error { return refusal }, want: refusal, barriers: true},
		{name: "discovery", result: func(*taskdir.ControlTransaction) error { return nil }},
		{name: "absence", result: func(*taskdir.ControlTransaction) error { return fmt.Errorf("listed record: %w", os.ErrNotExist) }, want: os.ErrNotExist},
		{name: "independent fault", result: func(tx *taskdir.ControlTransaction) error { return tx.Independent(independent) }, want: independent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, d := controlfixture.Open(t, taskdir.InitStore)
			_, err := d.Put("listed.json", controlfixture.Record{Request: "listed"})
			testassert.Must(t, err)
			fault := &prooffixture.VerificationFault{}
			s.SetFaultInjector(fault)
			if err = listingTransaction(t, d, tc.result); tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("listing transaction = %v, want %v", err, tc.want)
			}
			if !tc.barriers {
				prooffixture.AssertEvents(t, fault, nil)
				return
			}
			prooffixture.AssertEvents(t, fault, []string{"directory:" + controlfixture.GroupPath(s.Root), "parent:" + filepath.Dir(controlfixture.GroupPath(s.Root))})
			s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
			if err = listingTransaction(t, d, tc.result); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, refusal) {
				t.Fatalf("listing refusal over a failed proof = %v; want uncertain durability alone", err)
			}
		})
	}
}

// listingTransaction lists the control directory, then returns result.
func listingTransaction(t *testing.T, d *taskdir.ControlDir, result func(*taskdir.ControlTransaction) error) error {
	t.Helper()
	return d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		if _, err := tx.RecordNames(); err != nil {
			return err
		}
		return result(tx)
	})
}

// An observing transaction checks records without syncing anything, still
// rejects bytes that are not canonical, and cannot write or remove.
func TestControlObservationSyncsNothingAndCannotWrite(t *testing.T) {
	s, d := controlfixture.Open(t, taskdir.InitStore)
	record := controlfixture.Record{Request: "group-binding"}
	_, err := d.Put("request.json", record)
	testassert.Must(t, err)
	fault := &prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("an observation must not reach a barrier")}
	s.SetFaultInjector(fault)
	t.Cleanup(func() { s.SetFaultInjector(nil) })

	testassert.Must(t, d.TryObserve(t.Context(), func(tx *taskdir.ControlTransaction) error {
		return tx.Verify("request.json", record)
	}))
	prooffixture.AssertEvents(t, fault, nil)

	err = d.TryObserve(t.Context(), func(tx *taskdir.ControlTransaction) error {
		return tx.Verify("request.json", controlfixture.Record{Request: "another-binding"})
	})
	if !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("observation accepted different bytes: %v", err)
	}

	err = d.TryObserve(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put("observed.json", record)
		return putErr
	})
	if !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("observation write = %v, want an invalid permit", err)
	}
	if _, statErr := os.Lstat(filepath.Join(controlfixture.GroupPath(s.Root), "observed.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("observation created a record: %v", statErr)
	}

	cache := "observation-00000000000000000001.json"
	s.SetFaultInjector(nil)
	_, err = d.Put(cache, record)
	testassert.Must(t, err)
	s.SetFaultInjector(fault)
	err = d.TryObserve(t.Context(), func(tx *taskdir.ControlTransaction) error {
		return tx.RemoveCacheRecord("observation", 1, record)
	})
	if !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("observation cache removal = %v, want an invalid permit", err)
	}
	if _, statErr := os.Lstat(filepath.Join(controlfixture.GroupPath(s.Root), cache)); statErr != nil {
		t.Fatalf("observation removed a cache record: %v", statErr)
	}
	prooffixture.AssertEvents(t, fault, nil)
}

// A callback that takes an effect outside the journal proves what it
// verified first: Prove issues the pending barrier there and then, and the
// transaction does not repeat it when nothing further was verified.
func TestControlTransactionProveCoversAnEffectOutsideTheJournal(t *testing.T) {
	s, d := controlfixture.Open(t, taskdir.InitStore)
	witness := controlfixture.Record{Request: "witness"}
	_, err := d.Put("witness.json", witness)
	testassert.Must(t, err)
	fault := &prooffixture.VerificationFault{}
	s.SetFaultInjector(fault)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	want := []string{"directory:" + controlfixture.GroupPath(s.Root), "parent:" + filepath.Dir(controlfixture.GroupPath(s.Root))}
	testassert.Must(t, d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		if verifyErr := tx.Verify("witness.json", witness); verifyErr != nil {
			return verifyErr
		}
		if proveErr := tx.Prove(); proveErr != nil {
			return proveErr
		}
		prooffixture.AssertEvents(t, fault, want)
		return nil
	}))
	prooffixture.AssertEvents(t, fault, want)

	fault.FailAt, fault.Failure = "directory", errors.New("injected barrier failure")
	effect := false
	err = d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		if verifyErr := tx.Verify("witness.json", witness); verifyErr != nil {
			return verifyErr
		}
		if proveErr := tx.Prove(); proveErr != nil {
			return proveErr
		}
		effect = true
		return nil
	})
	if effect || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("effect after a failed proof = %v, %v; want no effect and uncertain durability", effect, err)
	}
}

// blockingProofFault holds the first directory barrier until released, then
// fails it and every later one.
// overlappingProofFault holds the first proof barrier open until released,
// passes the second, and fails any later one.
type overlappingProofFault struct {
	faultfixture.BaseFaultInjector
	mu       sync.Mutex
	barriers int
	entered  chan struct{}
	release  chan struct{}
}

func (f *overlappingProofFault) OnDirBarrier(string) error {
	f.mu.Lock()
	f.barriers++
	barrier := f.barriers
	f.mu.Unlock()
	switch barrier {
	case 1:
		close(f.entered)
		<-f.release
		return nil
	case 2:
		return nil
	default:
		return errors.New("injected redundant proof failure")
	}
}

func (f *overlappingProofFault) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.barriers
}

// A slow proof that began before a later record was verified finishes after
// the proof that covered both. It must not lower what is proven: the
// transaction then issues no further barrier, which here would fail.
func TestControlTransactionSlowProofDoesNotLowerALaterProof(t *testing.T) {
	s, d := controlfixture.Open(t, taskdir.InitStore)
	first, second := controlfixture.Record{Request: "first"}, controlfixture.Record{Request: "second"}
	_, err := d.Put("first.json", first)
	testassert.Must(t, err)
	_, err = d.Put("second.json", second)
	testassert.Must(t, err)
	fault := &overlappingProofFault{entered: make(chan struct{}), release: make(chan struct{})}
	s.SetFaultInjector(fault)
	t.Cleanup(func() { s.SetFaultInjector(nil) })

	var slow, later error
	err = d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		if verifyErr := tx.Verify("first.json", first); verifyErr != nil {
			return verifyErr
		}
		var helpers sync.WaitGroup
		helpers.Go(func() { slow = tx.Prove() })
		<-fault.entered
		if verifyErr := tx.Verify("second.json", second); verifyErr != nil {
			close(fault.release)
			helpers.Wait()
			return verifyErr
		}
		later = tx.Prove()
		close(fault.release)
		helpers.Wait()
		return nil
	})
	if slow != nil || later != nil || err != nil {
		t.Fatalf("overlapping proofs = %v and %v, transaction %v; want all to succeed", slow, later, err)
	}
	if barriers := fault.count(); barriers != 2 {
		t.Fatalf("transaction issued %d proof barriers, want the two overlapping ones", barriers)
	}
}

func readPublishedRecord(tx *taskdir.ControlTransaction) error {
	var got controlfixture.Record
	return tx.Read("published.json", &got)
}

func listControlRecords(tx *taskdir.ControlTransaction) error {
	_, err := tx.RecordNames()
	return err
}

func listThenReadPublished(tx *taskdir.ControlTransaction) error {
	names, err := tx.RecordNames()
	if err != nil {
		return err
	}
	if !slices.Contains(names, "published.json") {
		return errors.New("published record is not listed")
	}
	return readPublishedRecord(tx)
}

func readPublishedThenWrite(tx *taskdir.ControlTransaction) error {
	if err := readPublishedRecord(tx); err != nil {
		return err
	}
	_, err := tx.Put("dependent.json", controlfixture.Record{Request: "dependent"})
	return err
}

// A proving transaction owns the durability of every record it reads, not
// only of those it verifies: a plain read, alone or of a record a listing
// named, is proven before the transaction returns and before its next write.
func TestControlTransactionProvesPlainReads(t *testing.T) {
	for name, use := range map[string]func(*taskdir.ControlTransaction) error{
		"read": readPublishedRecord, "listing then reading a listed record": listThenReadPublished, "read before a write": readPublishedThenWrite,
	} {
		t.Run(name, func(t *testing.T) {
			s, d := controlfixture.Open(t, taskdir.InitStore)
			_, err := d.Put("published.json", controlfixture.Record{Request: "published"})
			testassert.Must(t, err)
			s.SetFaultInjector(prooffixture.Report("directory"))
			t.Cleanup(func() { s.SetFaultInjector(nil) })

			err = d.WithLock(t.Context(), use)
			if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, prooffixture.ErrReportBarrier) {
				t.Fatalf("proving %s with a failed barrier = %v; want uncertain durability", name, err)
			}
			if _, statErr := os.Lstat(filepath.Join(controlfixture.GroupPath(s.Root), "dependent.json")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("a write followed an unproven read: %v", statErr)
			}
			s.SetFaultInjector(nil)
			testassert.Must(t, d.WithLock(t.Context(), use))
		})
	}
}

// Absence and a listing prove nothing, and an observing transaction proves
// nothing at all: none of them reaches a barrier.
func TestControlTransactionProvesNoAbsenceAndNoObservation(t *testing.T) {
	s, d := controlfixture.Open(t, taskdir.InitStore)
	probe := prooffixture.Report("directory", "parent")
	s.SetFaultInjector(probe)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	err := d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		if listErr := listControlRecords(tx); listErr != nil {
			return listErr
		}
		if readErr := readPublishedRecord(tx); !task.RecordAbsent(readErr) {
			return errors.Join(errors.New("published record is present"), readErr)
		}
		return nil
	})
	if err != nil || len(probe.Events()) != 0 {
		t.Fatalf("absent read and empty listing = %v with barriers %v; want none", err, probe.Events())
	}

	s.SetFaultInjector(nil)
	_, err = d.Put("published.json", controlfixture.Record{Request: "published"})
	testassert.Must(t, err)
	s.SetFaultInjector(probe)
	// A listing is discovery: naming a record is not a read of it.
	if err = d.WithLock(t.Context(), listControlRecords); err != nil || len(probe.Events()) != 0 {
		t.Fatalf("a listing that names a record = %v with barriers %v; want none", err, probe.Events())
	}
	for name, use := range map[string]func(*taskdir.ControlTransaction) error{"read": readPublishedRecord, "listing": listControlRecords} {
		if err = d.ReadWithLock(t.Context(), taskdir.ObserveControlReads, use); err != nil || len(probe.Events()) != 0 {
			t.Fatalf("observing %s = %v with barriers %v; want none", name, err, probe.Events())
		}
	}
}

// An observing transaction proves nothing, so a callback that asks it for a
// proof is refused instead of told its records are durable.
func TestObservingControlTransactionRefusesToProve(t *testing.T) {
	_, d := controlfixture.Open(t, taskdir.InitStore)
	err := d.ReadWithLock(t.Context(), taskdir.ObserveControlReads, func(tx *taskdir.ControlTransaction) error { return tx.Prove() })
	if !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("proof from an observing transaction = %v; want an invalid permit", err)
	}
}

// A callback that swallows a failed prerequisite proof and retries its write
// in the same transaction still cannot write: the later barrier cannot prove
// what the failed one left uncertain. A fresh transaction proves and writes.
func TestControlTransactionKeepsItsFirstFailedProof(t *testing.T) {
	s, d := controlfixture.Open(t, taskdir.InitStore)
	witness, dependent := controlfixture.Record{Request: "witness"}, controlfixture.Record{Request: "dependent"}
	_, err := d.Put("witness.json", witness)
	testassert.Must(t, err)
	s.SetFaultInjector(&prooffixture.OneShot{})
	t.Cleanup(func() { s.SetFaultInjector(nil) })

	var retried bool
	var retryErr error
	err = d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		if verifyErr := tx.Verify("witness.json", witness); verifyErr != nil {
			return verifyErr
		}
		if _, putErr := tx.Put("dependent.json", dependent); putErr == nil {
			return errors.New("the first write succeeded over a failed proof")
		}
		retried, retryErr = tx.Put("dependent.json", dependent)
		return nil
	})
	if retried || !errors.Is(retryErr, prooferr.ErrUncertainDurability) {
		t.Fatalf("retried write after a failed proof = created %v, %v; want uncertain durability", retried, retryErr)
	}
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("transaction after a swallowed failed proof = %v, want uncertain durability", err)
	}
	if _, statErr := os.Lstat(filepath.Join(controlfixture.GroupPath(s.Root), "dependent.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("dependent record exists after a failed proof: %v", statErr)
	}

	err = d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		if verifyErr := tx.Verify("witness.json", witness); verifyErr != nil {
			return verifyErr
		}
		created, putErr := tx.Put("dependent.json", dependent)
		if !created && putErr == nil {
			return errors.New("fresh transaction found an existing dependent record")
		}
		return putErr
	})
	if err != nil {
		t.Fatalf("fresh transaction after the barrier recovered = %v, want a written record", err)
	}
}

// A value decided from verified records reaches the caller only when the
// transaction proves those records; otherwise the caller gets the zero value
// beside the failed proof and only the callback failures marked independent.
func TestControlValueReturnsItsValueOnlyAfterTheFinalProof(t *testing.T) {
	record := controlfixture.Record{Request: "winner"}
	refusal := errors.New("refused on the verified record")
	independent := errors.New("independent callback fault")
	cases := []struct {
		name        string
		fault       bool
		callback    error
		mark        bool
		wantValue   string
		wantErrs    []error
		wantAbsents []error
	}{
		{name: "proven", wantValue: "winner"},
		{name: "failed proof", fault: true, wantErrs: []error{prooferr.ErrUncertainDurability}},
		{name: "callback failure", callback: refusal, wantErrs: []error{refusal}},
		{name: "callback refusal beside a failed proof", fault: true, callback: refusal, wantErrs: []error{prooferr.ErrUncertainDurability}, wantAbsents: []error{refusal}},
		{name: "marked callback fault beside a failed proof", fault: true, callback: independent, mark: true, wantErrs: []error{independent, prooferr.ErrUncertainDurability}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, d := controlfixture.Open(t, taskdir.InitStore)
			_, err := d.Put("winner.json", record)
			testassert.Must(t, err)
			if tc.fault {
				s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
				t.Cleanup(func() { s.SetFaultInjector(nil) })
			}
			run := func(fn func(*taskdir.ControlTransaction) error) error { return d.WithLock(context.Background(), fn) }
			value, err := taskdir.ControlValue(run, func(tx *taskdir.ControlTransaction) (string, error) {
				var read controlfixture.Record
				if readErr := tx.Read("winner.json", &read); readErr != nil {
					return "", readErr
				}
				if tc.mark {
					return read.Request, tx.Independent(tc.callback)
				}
				return read.Request, tc.callback
			})
			requireControlValue(t, value, err, tc.wantValue, tc.wantErrs)
			for _, absent := range tc.wantAbsents {
				if errors.Is(err, absent) {
					t.Fatalf("ControlValue error = %v; released unmarked %v", err, absent)
				}
			}
		})
	}
}

func requireControlValue(t *testing.T, value string, err error, wantValue string, wantErrs []error) {
	t.Helper()
	if value != wantValue {
		t.Fatalf("ControlValue value = %q, want %q (err %v)", value, wantValue, err)
	}
	if len(wantErrs) == 0 && err != nil {
		t.Fatalf("ControlValue error = %v, want none", err)
	}
	for _, want := range wantErrs {
		if !errors.Is(err, want) {
			t.Fatalf("ControlValue error = %v, want %v", err, want)
		}
	}
}

// A refusal decided from a listing alone is released only once the listed
// entries are proven; a failed proof carries no class beside it.
func TestControlRefusalOnAListingFollowsItsProof(t *testing.T) {
	s, d := controlfixture.Open(t, taskdir.InitStore)
	_, err := d.Put("listed.json", controlfixture.Record{Request: "listed"})
	testassert.Must(t, err)
	refuse := func() error {
		return d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
			names, namesErr := tx.RecordNames()
			if namesErr != nil {
				return namesErr
			}
			if len(names) == 0 {
				return errors.New("listing found no records")
			}
			return tx.Refuse(task.ErrEvidenceFault)
		})
	}
	s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
	err = refuse()
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("refusal on an unproven listing = %v; want uncertain durability, not an evidence fault", err)
	}
	if err = refuse(); !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("refusal on a proven listing = %v, want an evidence fault", err)
	}
}

// A waiting observing transaction reads and checks current records without
// a barrier, so it cannot fail on one; the proving reading still does.
func TestObservingReadWithLockIssuesNoBarrier(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	d, err := s.OpenInspectionGroup(true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })
	want := controlfixture.Record{Request: "published"}
	_, err = d.Put("published.json", want)
	testassert.Must(t, err)
	probe := prooffixture.FailAll()
	s.SetFaultInjector(probe)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	read := func(reading taskdir.ControlReading) (controlfixture.Record, error) {
		var got controlfixture.Record
		return got, d.ReadWithLock(t.Context(), reading, func(tx *taskdir.ControlTransaction) error {
			if readErr := tx.Read("published.json", &got); readErr != nil {
				return readErr
			}
			return tx.Verify("published.json", got)
		})
	}
	got, err := read(taskdir.ObserveControlReads)
	if err != nil || got != want || len(probe.Events()) != 0 {
		t.Fatalf("observing read = %+v, %v with barriers %v; want the record and none", got, err, probe.Events())
	}
	if _, err = read(taskdir.ProveControlReads); !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, prooffixture.ErrReportBarrier) {
		t.Fatalf("proving read with a failed barrier = %v; want uncertain durability", err)
	}
	s.SetFaultInjector(nil)
	got, err = read(taskdir.ProveControlReads)
	if err != nil || got != want {
		t.Fatalf("proving read after the barrier recovered = %+v, %v", got, err)
	}
}
