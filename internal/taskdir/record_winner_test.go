package taskdir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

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
