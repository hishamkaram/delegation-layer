package testsupport

import (
	"errors"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// RefuseProofs rejects directory proofs while armed after letting Pass
// barriers through. A transaction reads and validates its records first, so
// only its proof fails.
type RefuseProofs struct {
	faultfixture.BaseFaultInjector
	Armed bool
	Pass  int
}

func (f *RefuseProofs) OnDirBarrier(string) error {
	if !f.Armed {
		return nil
	}
	if f.Pass > 0 {
		f.Pass--
		return nil
	}
	return errors.New("injected proof failure")
}

// ProvenReaders lists acting reads and the number of
// barriers each may pass before failing its proof.
type ProvenReaders struct {
	Store   *taskdir.Store
	Readers map[string]func() (any, error)
	Passing map[string]int
}

func RequireReadersProveTheirRecord(t *testing.T, fixture ProvenReaders) {
	t.Helper()
	fault := &RefuseProofs{}
	fixture.Store.SetFaultInjector(fault)
	t.Cleanup(func() { fixture.Store.SetFaultInjector(nil) })
	for name, read := range fixture.Readers {
		t.Run(name, func(t *testing.T) {
			fault.Armed = true
			for attempt := range 2 {
				fault.Pass = fixture.Passing[name]
				value, readErr := read()
				if !errors.Is(readErr, prooferr.ErrUncertainDurability) || !reflect.ValueOf(value).IsZero() {
					t.Fatalf("attempt %d with a failed proof = %+v, %v; want no record and uncertain durability", attempt, value, readErr)
				}
			}
			fault.Armed = false
			value, readErr := read()
			if readErr != nil || reflect.ValueOf(value).IsZero() {
				t.Fatalf("read after the proof recovered = %+v, %v; want the record", value, readErr)
			}
		})
	}
}
