package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

// concurrentPublishBarriers counts, per publisher race, the publication
// barriers of one destination and the repair proofs of its directory, and
// optionally fails the repair proofs. It is called from every publisher.
type concurrentPublishBarriers struct {
	faultfixture.BaseFaultInjector
	dir, name  string
	failRepair bool

	mu           sync.Mutex
	publications int
	repairs      int
}

func (b *concurrentPublishBarriers) OnPostLinkDirBarrier(dest string) error {
	if dest == filepath.Join(b.dir, b.name) {
		b.mu.Lock()
		b.publications++
		b.mu.Unlock()
	}
	return nil
}

func (b *concurrentPublishBarriers) OnDirBarrier(path string) error {
	if path != b.dir {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.repairs++
	if b.failRepair {
		return errors.New("injected loser repair barrier fault")
	}
	return nil
}

const concurrentPublishers = 8

// racePublishers opens one settled handle per publisher and releases them
// together into a create-once Put of the same record.
func racePublishers(t *testing.T, s *Store, id string, barriers *concurrentPublishBarriers) (created []bool, errs []error, dirs []*ControlDir) {
	t.Helper()
	dirs = make([]*ControlDir, concurrentPublishers)
	for i := range dirs {
		d, err := s.OpenInspection(id, true)
		testassert.Must(t, err)
		t.Cleanup(func() { testassert.Must(t, d.Close()) })
		// A read outside a transaction settles the barrier the open left
		// owing, so the race below counts only publication and repair.
		var absent controlfixture.Record
		if err = d.Read("submission.json", &absent); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fixture record before the race = %v, want absent", err)
		}
		dirs[i] = d
	}
	barriers.dir, barriers.name = dirs[0].dir, "submission.json"
	s.SetFaultInjector(barriers)
	t.Cleanup(func() { s.SetFaultInjector(nil) })

	created, errs = make([]bool, len(dirs)), make([]error, len(dirs))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, d := range dirs {
		wg.Go(func() {
			<-start
			created[i], errs[i] = d.Put("submission.json", controlfixture.Record{Request: "one"})
		})
	}
	close(start)
	wg.Wait()
	return created, errs, dirs
}

func countCreated(created []bool) int {
	winners := 0
	for _, won := range created {
		if won {
			winners++
		}
	}
	return winners
}

// Concurrent publishers of one create-once record produce exactly one fresh
// publication. Every loser still proves the winner it found before reporting
// it, which also repairs a winner whose publisher stopped before its own
// barrier, and every publisher then reads the same record.
func TestConcurrentCreateOncePublishersShareOneProvenWinner(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	barriers := &concurrentPublishBarriers{}
	created, errs, dirs := racePublishers(t, s, strings.Repeat("d", 32), barriers)
	for i, err := range errs {
		if err != nil {
			t.Fatalf("publisher %d: %v", i, err)
		}
	}
	if winners := countCreated(created); winners != 1 {
		t.Fatalf("fresh publications = %d (%v), want exactly one", winners, created)
	}
	if barriers.publications != 1 || barriers.repairs != concurrentPublishers-1 {
		t.Fatalf("barriers: %d publication, %d loser repairs; want 1 and %d", barriers.publications, barriers.repairs, concurrentPublishers-1)
	}
	for i, d := range dirs {
		var got controlfixture.Record
		if err := d.Read("submission.json", &got); err != nil || got != (controlfixture.Record{Request: "one"}) {
			t.Fatalf("publisher %d reads %+v, %v; want the one published record", i, got, err)
		}
	}
}

// A loser whose repair proof fails reports uncertain durability instead of
// the winner it merely saw; the winner's own publication is unaffected.
func TestConcurrentCreateOnceLoserRefusesAnUnprovenWinner(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	barriers := &concurrentPublishBarriers{failRepair: true}
	created, errs, _ := racePublishers(t, s, strings.Repeat("e", 32), barriers)
	if winners := countCreated(created); winners != 1 {
		t.Fatalf("fresh publications = %d (%v), want exactly one", winners, created)
	}
	for i, err := range errs {
		switch {
		case created[i] && err != nil:
			t.Fatalf("winner %d: %v", i, err)
		case !created[i] && !errors.Is(err, prooferr.ErrUncertainDurability):
			t.Fatalf("loser %d over an unproven winner = %v, want uncertain durability", i, err)
		}
	}
	if barriers.repairs != concurrentPublishers-1 {
		t.Fatalf("loser repair proofs = %d, want %d", barriers.repairs, concurrentPublishers-1)
	}
}

// A put that meets a different existing record reports an evidence fault
// only once that record is proven; until then the verdict is uncertain.
func TestControlPutConflictFollowsTheWinnerProof(t *testing.T) {
	s, d := controlfixture.Open(t, InitStore)
	_, err := d.Put("winner.json", controlfixture.Record{Request: "winner"})
	testassert.Must(t, err)
	candidate := controlfixture.Record{Request: "candidate"}

	s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
	created, err := d.PutContext(t.Context(), "winner.json", candidate)
	s.SetFaultInjector(nil)
	if created || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("put over an unproven different winner = created %v, %v; want uncertain durability, not an evidence fault", created, err)
	}
	created, err = d.PutContext(t.Context(), "winner.json", candidate)
	if created || !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("put over a proven different winner = created %v, %v; want an evidence fault", created, err)
	}
}

// A put that meets a longer existing record reads the whole record within the
// control-record bound and proves it before the conflict verdict.
func TestControlPutLongerWinnerFollowsItsProof(t *testing.T) {
	s, d := controlfixture.Open(t, InitStore)
	_, err := d.Put("winner.json", controlfixture.Record{Request: "a much longer winning request than the candidate"})
	testassert.Must(t, err)
	candidate := controlfixture.Record{Request: "short"}

	s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
	created, err := d.PutContext(t.Context(), "winner.json", candidate)
	s.SetFaultInjector(nil)
	if created || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("put over an unproven longer winner = created %v, %v; want uncertain durability, not an evidence fault", created, err)
	}
	created, err = d.PutContext(t.Context(), "winner.json", candidate)
	if created || !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("put over a proven longer winner = created %v, %v; want a plain evidence fault", created, err)
	}
}

// A transaction put that meets an existing winner counts that read: a failed
// winner proof latches, so a later write in the same callback is refused
// even when the callback ignores the failure.
func TestControlTransactionPutLatchesAFailedWinnerProof(t *testing.T) {
	s, d := controlfixture.Open(t, InitStore)
	winner := controlfixture.Record{Request: "winner"}
	_, err := d.Put("winner.json", winner)
	testassert.Must(t, err)
	s.SetFaultInjector(&prooffixture.OneShot{})
	t.Cleanup(func() { s.SetFaultInjector(nil) })

	var winnerErr, laterErr error
	var laterCreated bool
	err = d.WithLock(t.Context(), func(tx *ControlTransaction) error {
		_, winnerErr = tx.Put("winner.json", winner)
		laterCreated, laterErr = tx.Put("later.json", controlfixture.Record{Request: "later"})
		return nil
	})
	if !errors.Is(winnerErr, prooferr.ErrUncertainDurability) {
		t.Fatalf("put over an unproven identical winner = %v, want uncertain durability", winnerErr)
	}
	if laterCreated || !errors.Is(laterErr, prooferr.ErrUncertainDurability) {
		t.Fatalf("later put after a failed winner proof = created %v, %v; want refused with uncertain durability", laterCreated, laterErr)
	}
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("transaction after a failed winner proof = %v, want uncertain durability", err)
	}
	if _, statErr := os.Lstat(filepath.Join(d.dir, "later.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("later record after a failed winner proof: %v, want absent", statErr)
	}
}

// A put that meets an existing record beyond the control-record bound has
// read that record: standalone and transactional winner verification prove
// it before the oversized verdict, which keeps its bounded-read error.
func TestControlPutOversizedWinnerFollowsItsProof(t *testing.T) {
	candidate := controlfixture.Record{Request: "candidate"}
	oversized := []byte(`{"request":"winner"}` + "\n" + strings.Repeat(" ", controlrecord.MaxControlRecordSize))
	for name, put := range map[string]func(d *ControlDir) (bool, error){
		"standalone": func(d *ControlDir) (bool, error) { return d.PutContext(t.Context(), "winner.json", candidate) },
		"transaction": func(d *ControlDir) (created bool, err error) {
			err = d.WithLock(t.Context(), func(tx *ControlTransaction) error {
				var putErr error
				created, putErr = tx.Put("winner.json", candidate)
				return putErr
			})
			return created, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, d := controlfixture.Open(t, InitStore)
			testassert.Must(t, os.WriteFile(filepath.Join(d.dir, "winner.json"), oversized, 0o600))
			s.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
			created, err := put(d)
			s.SetFaultInjector(nil)
			if created || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, controlrecord.ErrControlRecordTooBig) {
				t.Fatalf("put over an unproven oversized winner = created %v, %v; want uncertain durability, not a verdict", created, err)
			}
			created, err = put(d)
			if created || !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, controlrecord.ErrControlRecordTooBig) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("put over a proven oversized winner = created %v, %v; want an oversized evidence fault", created, err)
			}
		})
	}
}
