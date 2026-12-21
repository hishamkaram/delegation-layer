package taskdir

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func TestCancelledWinnerKeepsItsDescriptorFailure(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	for _, raced := range []bool{false, true} {
		name := fmt.Sprintf("cancelled-%v.json", raced)
		path := filepath.Join(td.Dir, name)
		testassert.Must(t, os.WriteFile(path, []byte("{}\n"), 0o600))
		ctx, cancel := context.WithCancel(t.Context())
		reads := 0
		readSame := func() (bool, error) {
			reads++
			if raced && reads == 1 {
				return false, fs.ErrNotExist
			}
			parent, err := os.Open(td.Dir)
			testassert.Must(t, err)
			testassert.Must(t, parent.Close())
			_, err = privatefile.FinishOpen(parent, nil, os.ErrNotExist)
			cancel()
			return false, recordfault.Fact(s.Root, s.RootID, path, recordfault.Open(err))
		}
		err := td.recordSameContext(ctx, name, struct{}{}, readSame)
		cancel()
		if !errors.Is(err, context.Canceled) || !errors.Is(err, os.ErrClosed) || errors.Is(err, os.ErrNotExist) || errors.Is(err, task.ErrEvidenceFault) {
			t.Errorf("raced=%v: cancelled winner returned %v", raced, err)
		}
		testassert.Must(t, td.recordSameContext(t.Context(), name, struct{}{}, func() (bool, error) {
			var saved struct{}
			return true, s.readRecord(path, &saved)
		}))
	}
}

func TestRecordSameKeepsCloseWithoutDecidingAnUnprovenWinner(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	const name = "unsafe.json"
	path := filepath.Join(td.Dir, name)
	testassert.Must(t, os.WriteFile(path, []byte("{}"), 0o600))
	testassert.Must(t, os.Chmod(path, 0o644))
	read := func() (bool, error) {
		parent, err := os.Open(td.Dir)
		testassert.Must(t, err)
		testassert.Must(t, parent.Close())
		leaf, err := os.Open(path)
		testassert.Must(t, err)
		_, err = privatefile.FinishOpen(parent, leaf, privatefile.Validate(leaf, false))
		return false, recordfault.Fact(s.Root, s.RootID, path, recordfault.Open(err))
	}
	fault := &prooffixture.WinnerFault{}
	s.SetFaultInjector(fault)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	err := td.recordSame(name, struct{}{}, read)
	if fault.Acknowledgements() != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, os.ErrClosed) || errors.Is(err, task.ErrEvidenceFault) {
		t.Errorf("unproven winner with a failed descriptor close: %v", err)
	}
	s.SetFaultInjector(nil)
	err = td.recordSame(name, struct{}{}, read)
	if errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("proven winner lost a cause: %v", err)
	}
}

func TestRecordSameDoesNotCreateAfterMarkedDependencyFailure(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	name := "marked-dependency.json"
	wantErr := errors.Join(taskfault.ErrIdentityMismatch, os.ErrNotExist)

	err := td.recordSame(name, map[string]string{"value": "candidate"}, func() (bool, error) {
		return false, wantErr
	})
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recordSame error = %v, want identity mismatch and os.ErrNotExist", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, name))
}

func TestRecordSameContextDoesNotCreateAfterMarkedDependencyFailure(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	name := "marked-dependency-context.json"
	wantErr := errors.Join(taskfault.ErrIdentityMismatch, os.ErrNotExist)

	err := td.recordSameContext(t.Context(), name, map[string]string{"value": "candidate"}, func() (bool, error) {
		return false, wantErr
	})
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recordSameContext error = %v, want identity mismatch and os.ErrNotExist", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, name))
}

// A winner that raced the candidate's publication is compared only after it
// is proven durable.
func TestRecordSameRacedWinnerMismatchFollowsItsProof(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	entries := map[string]func(name string, readSame func() (bool, error)) error{
		"recordSame": func(name string, readSame func() (bool, error)) error {
			return td.recordSame(name, map[string]string{"value": "candidate"}, readSame)
		},
		"recordSameContext": func(name string, readSame func() (bool, error)) error {
			return td.recordSameContext(t.Context(), name, map[string]string{"value": "candidate"}, readSame)
		},
	}
	for label, record := range entries {
		name := "raced-" + label + ".json"
		testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, name), []byte(`{"value":"winner"}`+"\n"), 0o600))
		reads := 0
		readSame := func() (bool, error) {
			reads++
			if reads == 1 {
				return false, fs.ErrNotExist
			}
			return false, nil
		}
		fault := &prooffixture.WinnerFault{}
		s.SetFaultInjector(fault)
		err := record(name, readSame)
		s.SetFaultInjector(nil)
		if reads != 2 {
			t.Fatalf("%s read the winner %d times, want the raced comparison", label, reads)
		}
		prooffixture.RequireUnproven(t, label, err, fault)
	}
}

// An existing winner that decodes but fails its semantic check is a verdict
// on that winner, released only once it is proven; the raced winner too.
func TestRecordSameInvalidWinnerFollowsItsProof(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	entries := map[string]func(name string, readSame func() (bool, error)) error{
		"recordSame": func(name string, readSame func() (bool, error)) error {
			return td.recordSame(name, map[string]string{"value": "candidate"}, readSame)
		},
		"recordSameContext": func(name string, readSame func() (bool, error)) error {
			return td.recordSameContext(t.Context(), name, map[string]string{"value": "candidate"}, readSame)
		},
	}
	for label, record := range entries {
		for _, raced := range []bool{false, true} {
			name := fmt.Sprintf("invalid-%s-%v.json", label, raced)
			testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, name), []byte(`{"value":"winner"}`+"\n"), 0o600))
			reads := 0
			readSame := func() (bool, error) {
				reads++
				if raced && reads == 1 {
					return false, fs.ErrNotExist
				}
				return false, taskfault.ErrIdentityMismatch
			}
			fault := &prooffixture.WinnerFault{}
			s.SetFaultInjector(fault)
			err := record(name, readSame)
			s.SetFaultInjector(nil)
			prooffixture.RequireUnproven(t, fmt.Sprintf("%s raced=%v", label, raced), err, fault)
			reads = 0
			if err = record(name, readSame); !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("%s raced=%v over a proven invalid winner = %v, want an identity mismatch", label, raced, err)
			}
		}
	}
}
