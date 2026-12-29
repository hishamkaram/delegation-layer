package journalproof_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	"golang.org/x/sys/unix"
)

type derivedControlRecord struct{ tx *taskdir.ControlTransaction }

func (r derivedControlRecord) MarshalJSON() ([]byte, error) {
	var source controlfixture.Record
	if err := r.tx.Read("source.json", &source); err != nil {
		return nil, err
	}
	return controlrecord.MarshalCanonical(source)
}

func TestControlPutProvesReadsDuringEncodingBeforeStaging(t *testing.T) {
	s, d := controlfixture.Open(t, taskdir.InitStore)
	_, err := d.Put("source.json", controlfixture.Record{Request: "input"})
	testassert.Must(t, err)
	fault := &prooffixture.VerificationFault{FailAt: "directory", Failure: os.ErrPermission}
	s.SetFaultInjector(fault)
	write := func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put("derived.json", derivedControlRecord{tx})
		return putErr
	}
	err = d.WithLock(t.Context(), write)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("derived write = %v, want failed input proof", err)
	}
	if _, err = os.Stat(filepath.Join(controlfixture.GroupPath(s.Root), "derived.json")); !errors.Is(err, os.ErrNotExist) || fault.Stages != 0 {
		t.Fatalf("staged before input proof: stages=%d, stat=%v", fault.Stages, err)
	}
	fault.FailAt = ""
	testassert.Must(t, d.WithLock(t.Context(), write))
	if fault.Stages != 1 {
		t.Fatalf("retry staged %d times, want once", fault.Stages)
	}
}

func TestControlTransactionVerifyExistingDoesNotStage(t *testing.T) {
	s, d := controlfixture.Open(t, taskdir.InitStore)
	record := controlfixture.Record{Request: "group-binding"}
	_, err := d.Put("request-v2.json", record)
	testassert.Must(t, err)
	path := filepath.Join(controlfixture.GroupPath(s.Root), "request-v2.json")
	before, err := os.Stat(path)
	testassert.Must(t, err)
	data := testfiles.Read(t, path)
	fault := &prooffixture.VerificationFault{}
	s.SetFaultInjector(fault)

	testassert.Must(t, d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		return tx.Verify("request-v2.json", record)
	}))
	prooffixture.AssertEvents(t, fault, []string{"directory:" + controlfixture.GroupPath(s.Root), "parent:" + filepath.Dir(controlfixture.GroupPath(s.Root))})
	after, err := os.Stat(path)
	testassert.Must(t, err)
	if !os.SameFile(before, after) || !bytes.Equal(data, testfiles.Read(t, path)) {
		t.Fatal("verification changed the existing winner")
	}
	entries, err := os.ReadDir(controlfixture.GroupPath(s.Root))
	testassert.Must(t, err)
	if len(entries) != 2 {
		t.Fatalf("verification left unexpected directory entries: %v", entries)
	}
}

func TestControlTransactionVerifyMissingDoesNotCreate(t *testing.T) {
	for _, missingDirectory := range []bool{false, true} {
		name := "record"
		if missingDirectory {
			name = "directory"
		}
		t.Run(name, func(t *testing.T) {
			s, d := controlfixture.Open(t, taskdir.InitStore)
			fault := &prooffixture.VerificationFault{}
			s.SetFaultInjector(fault)
			err := d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
				if missingDirectory {
					if err := os.RemoveAll(controlfixture.GroupPath(s.Root)); err != nil {
						return err
					}
				}
				return tx.Verify("request.json", controlfixture.Record{Request: "missing"})
			})
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("missing %s lost its error identity: %v", name, err)
			}
			prooffixture.AssertEvents(t, fault, nil)
			testfiles.RequireAbsent(t, filepath.Join(controlfixture.GroupPath(s.Root), "request.json"))
			if missingDirectory {
				testfiles.RequireAbsent(t, controlfixture.GroupPath(s.Root))
			}
		})
	}
}

func TestControlTransactionVerifyRejectsNoncanonicalWinner(t *testing.T) {
	record := map[string]int{"a": 1, "b": 2}
	for name, data := range map[string]string{
		"reordered":       "{\"b\":2,\"a\":1}\n",
		"whitespace":      "{\"a\":1, \"b\":2}",
		"missing-newline": "{\"a\":1,\"b\":2}",
		"different":       "{\"a\":1,\"b\":3}\n",
		"oversized":       "{\"a\":1,\"b\":2}\n" + strings.Repeat(" ", controlrecord.MaxControlRecordSize),
	} {
		t.Run(name, func(t *testing.T) {
			s, d := controlfixture.Open(t, taskdir.InitStore)
			path := filepath.Join(controlfixture.GroupPath(s.Root), "request.json")
			testfiles.Write(t, path, []byte(data))
			verify := func() error {
				return d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
					return tx.Verify("request.json", record)
				})
			}
			// The disagreement is a verdict on what was read: a failed proof
			// of that read releases only its uncertainty.
			s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
			err := verify()
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, controlrecord.ErrControlRecordTooBig) {
				t.Fatalf("noncanonical winner over a failed proof = %v; want uncertain durability, not a verdict", err)
			}
			fault := &prooffixture.VerificationFault{}
			s.SetFaultInjector(fault)
			err = verify()
			if !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("noncanonical winner accepted: %v", err)
			}
			if name == "oversized" && !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
				t.Fatalf("oversized winner lost bounded-read error: %v", err)
			}
			prooffixture.AssertEvents(t, fault, []string{"directory:" + controlfixture.GroupPath(s.Root), "parent:" + filepath.Dir(controlfixture.GroupPath(s.Root))})

			cleanupErr := errors.New("injected cleanup failure")
			fault.CleanupErr = cleanupErr
			created, err := d.Put("request.json", record)
			if created || !errors.Is(err, cleanupErr) || !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("Put lost comparison or cleanup failure: created=%v err=%v", created, err)
			}
			if string(testfiles.Read(t, path)) != data {
				t.Fatal("rejected winner changed")
			}
		})
	}
}

func TestControlTransactionVerifyValidatesBeforeReading(t *testing.T) {
	for _, tc := range []struct {
		name   string
		file   string
		record any
		want   error
	}{
		{name: "traversal", file: "../request.json", record: func() {}, want: task.ErrEvidenceFault},
		{name: "lock-name", file: ".operation.lock", record: controlfixture.Record{}, want: task.ErrEvidenceFault},
		{name: "oversized-candidate", file: "request.json", record: controlfixture.Record{Request: strings.Repeat("x", controlrecord.MaxControlRecordSize)}, want: controlrecord.ErrControlRecordTooBig},
		{name: "marshal-failure", file: "request.json", record: func() {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, d := controlfixture.Open(t, taskdir.InitStore)
			fault := &prooffixture.VerificationFault{}
			s.SetFaultInjector(fault)
			err := d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
				return tx.Verify(tc.file, tc.record)
			})
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) || errors.Is(err, os.ErrNotExist) {
				t.Fatalf("invalid candidate was read or accepted: %v", err)
			}
			prooffixture.AssertEvents(t, fault, nil)
			testfiles.RequireAbsent(t, filepath.Join(controlfixture.GroupPath(s.Root), "request.json"))
		})
	}
}

func TestControlTransactionVerifyRejectsSymlink(t *testing.T) {
	s, d := controlfixture.Open(t, taskdir.InitStore)
	record := controlfixture.Record{Request: "outside"}
	data, err := controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	outside := filepath.Join(t.TempDir(), "outside.json")
	testfiles.Write(t, outside, data)
	testassert.Must(t, os.Symlink(outside, filepath.Join(controlfixture.GroupPath(s.Root), "request.json")))
	fault := &prooffixture.VerificationFault{}
	s.SetFaultInjector(fault)
	err = d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		return tx.Verify("request.json", record)
	})
	if !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("symlink winner accepted: %v", err)
	}
	prooffixture.AssertEvents(t, fault, nil)
}

func TestControlTransactionVerifyPreservesDurabilityFault(t *testing.T) {
	for _, barrier := range []string{"directory", "parent"} {
		t.Run(barrier, func(t *testing.T) {
			s, d := controlfixture.Open(t, taskdir.InitStore)
			record := controlfixture.Record{Request: "group-binding"}
			_, err := d.Put("request.json", record)
			testassert.Must(t, err)
			barrierErr := errors.Join(prooferr.ErrUncertainDurability, errors.New("injected directory barrier failure"))
			fault := &prooffixture.VerificationFault{FailAt: barrier, Failure: barrierErr}
			s.SetFaultInjector(fault)
			err = d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
				return tx.Verify("request.json", record)
			})
			if !errors.Is(err, barrierErr) || !errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("verification hid durability fault: %v", err)
			}
			want := []string{"directory:" + controlfixture.GroupPath(s.Root)}
			if barrier == "parent" {
				want = append(want, "parent:"+filepath.Dir(controlfixture.GroupPath(s.Root)))
			}
			prooffixture.AssertEvents(t, fault, want)

			cleanupErr := errors.New("injected cleanup failure")
			fault.CleanupErr = cleanupErr
			created, err := d.Put("request.json", record)
			if created || !errors.Is(err, cleanupErr) || !errors.Is(err, barrierErr) {
				t.Fatalf("Put lost durability or cleanup failure: created=%v err=%v", created, err)
			}
			s.SetFaultInjector(nil)
			testassert.Must(t, d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
				return tx.Verify("request.json", record)
			}))
		})
	}
}

func TestControlVerificationBarrierFailureIsNotRecordAbsence(t *testing.T) {
	for _, tc := range []struct {
		method  string
		barrier string
	}{
		{method: "verify", barrier: "directory"},
		{method: "verify", barrier: "parent"},
		{method: "replay", barrier: "directory"},
		{method: "replay", barrier: "parent"},
	} {
		t.Run(tc.method+"/"+tc.barrier, func(t *testing.T) {
			s, d := controlfixture.Open(t, taskdir.InitStore)
			record := controlfixture.Record{Request: "group-binding"}
			created, err := d.Put("request.json", record)
			testassert.Must(t, err)
			if !created {
				t.Fatal("fixture did not create its record")
			}
			path := filepath.Join(controlfixture.GroupPath(s.Root), "request.json")
			before := testfiles.Read(t, path)
			fault := &prooffixture.VerificationFault{FailAt: tc.barrier, Failure: os.ErrNotExist}
			s.SetFaultInjector(fault)
			t.Cleanup(func() { s.SetFaultInjector(nil) })

			if tc.method == "verify" {
				err = d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
					return tx.Verify("request.json", record)
				})
			} else {
				created, err = d.Put("request.json", record)
				if created {
					t.Fatal("replay granted another record claim")
				}
			}
			if !errors.Is(err, os.ErrNotExist) || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) || task.RecordAbsent(err) {
				t.Fatalf("verification barrier failure = %v; want uncertain durability, neither absence nor an evidence fault", err)
			}
			if !bytes.Equal(before, testfiles.Read(t, path)) {
				t.Fatal("verification changed the existing record")
			}

			s.SetFaultInjector(nil)
			testassert.Must(t, d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
				return tx.Verify("request.json", record)
			}))
		})
	}
}

func TestControlTransactionVerifyRejectsInactiveScope(t *testing.T) {
	_, d := controlfixture.Open(t, taskdir.InitStore)
	var retained *taskdir.ControlTransaction
	testassert.Must(t, d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		retained = tx
		return nil
	}))
	testassert.Must(t, d.Close())
	for _, tx := range []*taskdir.ControlTransaction{nil, {}, retained} {
		if err := tx.Verify("../invalid.json", func() {}); !errors.Is(err, os.ErrClosed) {
			t.Fatalf("inactive transaction did not reject before validation: %v", err)
		}
	}
}

// The transaction's proof of what it verified completes before the operation
// lease is released, so no other transaction can run ahead of it.
func TestControlTransactionProvesVerifiedRecordsBeforeUnlock(t *testing.T) {
	s, d := controlfixture.Open(t, taskdir.InitStore)
	d2, err := s.OpenInspectionGroup(false)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d2.Close()) })
	record := controlfixture.Record{Request: "group-binding"}
	_, err = d.Put("request.json", record)
	testassert.Must(t, err)
	started := make(chan struct{})
	release := make(chan struct{})
	s.SetFaultInjector(&controlVerifyBlockingBarrier{started: started, release: release})
	transactionDone := make(chan error, 1)
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	transactionJoined := make(chan struct{})
	t.Cleanup(func() {
		unblock()
		select {
		case <-transactionJoined:
		case <-time.After(hanglimit.Duration):
			t.Error("transaction did not join after release")
		}
	})
	go func() {
		defer close(transactionJoined)
		transactionDone <- d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
			return tx.Verify("request.json", record)
		})
	}()
	select {
	case <-started:
	case transactionErr := <-transactionDone:
		t.Fatalf("transaction finished without proving its verification: %v", transactionErr)
	case <-time.After(hanglimit.Duration):
		t.Fatal("transaction did not reach its proof barrier")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	err = d2.WithLock(ctx, func(_ *taskdir.ControlTransaction) error {
		t.Error("second transaction entered before the proof completed")
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("operation lease was not retained through the proof: %v", err)
	}
	unblock()
	testassert.Must(t, <-transactionDone)
}

type controlVerifyBlockingBarrier struct {
	faultfixture.BaseFaultInjector
	started chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (f *controlVerifyBlockingBarrier) OnDirBarrier(_ string) error {
	f.once.Do(func() { close(f.started) })
	<-f.release
	return nil
}

// A duplicate stage that matches its committed record is recognized with the
// records it read proven once, with the transaction's other reads. One that
// disagrees, meets a different or oversized committed record, or is
// oversized itself, is an evidence fault only once the records read are
// proven.
func TestVerifyStageRecordDisagreementFollowsItsProof(t *testing.T) {
	stageName := "stage." + strings.Repeat("a", 32) + ".tmp"
	candidate := controlfixture.Record{Request: "candidate"}
	verify := func(d *taskdir.ControlDir) error {
		return d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
			return tx.VerifyStageRecord(stageName, "record.json", candidate)
		})
	}
	canonical, err := recordcodec.MarshalControl(candidate)
	testassert.Must(t, err)

	s, d := controlfixture.Open(t, taskdir.InitStore)
	_, err = d.Put("record.json", candidate)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(controlfixture.GroupPath(s.Root), stageName), canonical, 0o600))
	s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
	if err = verify(d); !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("matching stage over unproven records = %v, want uncertain durability", err)
	}
	fault := &prooffixture.VerificationFault{}
	s.SetFaultInjector(fault)
	testassert.Must(t, verify(d))
	s.SetFaultInjector(nil)
	prooffixture.AssertEvents(t, fault, []string{"directory:" + controlfixture.GroupPath(s.Root), "parent:" + filepath.Dir(controlfixture.GroupPath(s.Root))})
	oversized := append(append([]byte{}, canonical...), []byte(strings.Repeat(" ", controlrecord.MaxControlRecordSize))...)

	for name, arrange := range map[string]func(t *testing.T, d *taskdir.ControlDir, directory string){
		"stage": func(t *testing.T, d *taskdir.ControlDir, directory string) {
			_, putErr := d.Put("record.json", candidate)
			testassert.Must(t, putErr)
			testassert.Must(t, os.WriteFile(filepath.Join(directory, stageName), []byte(`{"request":"other"}`+"\n"), 0o600))
		},
		"longer record": func(t *testing.T, d *taskdir.ControlDir, directory string) {
			_, putErr := d.Put("record.json", controlfixture.Record{Request: "a much longer committed request than the candidate"})
			testassert.Must(t, putErr)
			testassert.Must(t, os.WriteFile(filepath.Join(directory, stageName), canonical, 0o600))
		},
		"oversized stage": func(t *testing.T, d *taskdir.ControlDir, directory string) {
			_, putErr := d.Put("record.json", candidate)
			testassert.Must(t, putErr)
			testassert.Must(t, os.WriteFile(filepath.Join(directory, stageName), oversized, 0o600))
		},
		"oversized record": func(t *testing.T, d *taskdir.ControlDir, directory string) {
			testassert.Must(t, os.WriteFile(filepath.Join(directory, "record.json"), oversized, 0o600))
			testassert.Must(t, os.WriteFile(filepath.Join(directory, stageName), canonical, 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, d := controlfixture.Open(t, taskdir.InitStore)
			arrange(t, d, controlfixture.GroupPath(s.Root))
			s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
			err := verify(d)
			s.SetFaultInjector(nil)
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("disagreement over unproven records = %v; want uncertain durability, not an evidence fault", err)
			}
			err = verify(d)
			if !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("disagreement over proven records = %v, want an evidence fault", err)
			}
			if oversizedCase := strings.HasPrefix(name, "oversized"); oversizedCase != errors.Is(err, controlrecord.ErrControlRecordTooBig) {
				t.Fatalf("disagreement over proven records = %v; bounded-read error expected only when oversized", err)
			}
		})
	}
}

// A stage-shaped symlink is a refused open, a finding about that entry and
// not I/O: beside a failed proof of the committed record read before it, the
// refusal is withheld; once proven it is reported.
func TestVerifyStageRecordRefusedSymlinkIsNoIndependentFault(t *testing.T) {
	stageName := "stage." + strings.Repeat("b", 32) + ".tmp"
	candidate := controlfixture.Record{Request: "candidate"}
	s, d := controlfixture.Open(t, taskdir.InitStore)
	_, err := d.Put("record.json", candidate)
	testassert.Must(t, err)
	testassert.Must(t, os.Symlink(filepath.Join(controlfixture.GroupPath(s.Root), "record.json"), filepath.Join(controlfixture.GroupPath(s.Root), stageName)))
	verify := func() error {
		return d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
			return tx.VerifyStageRecord(stageName, "record.json", candidate)
		})
	}
	s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
	err = verify()
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, unix.ELOOP) {
		t.Fatalf("stage symlink beside a failed proof = %v; want uncertain durability without the refused open", err)
	}
	if err = verify(); !errors.Is(err, unix.ELOOP) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("stage symlink over a proven record = %v, want the refused open", err)
	}
}

// A cache generation that differs from, or exceeds, the owner's expected
// value is refused only once its read is proven, and stays in place.
func TestControlCacheComparisonFollowsItsProof(t *testing.T) {
	for name, oversized := range map[string]bool{"different": false, "oversized": true} {
		t.Run(name, func(t *testing.T) {
			s, d := controlfixture.Open(t, taskdir.InitStore)
			path := filepath.Join(controlfixture.GroupPath(s.Root), "observation-00000000000000000001.json")
			if oversized {
				testassert.Must(t, os.WriteFile(path, controlfixture.OversizedRecord(), 0o600))
			} else {
				_, err := d.Put("observation-00000000000000000001.json", controlfixture.Record{Request: "saved"})
				testassert.Must(t, err)
			}
			prooffixture.RequireComparison(t, "cache removal", oversized, func() error {
				return d.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
					return tx.RemoveCacheRecord("observation", 1, controlfixture.Record{Request: "expected"})
				})
			}, func() func() {
				s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
				return func() { s.SetFaultInjector(nil) }
			})
			if _, err := os.Lstat(path); err != nil {
				t.Fatalf("refused cache generation removed: %v", err)
			}
		})
	}
}
