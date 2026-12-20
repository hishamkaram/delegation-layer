package collection

import (
	"os"
	"path/filepath"
	"testing"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/lifetimefixture"
	"golang.org/x/sys/unix"
)

// runLockRelease runs once, when the gated lease probe releases .run.lock:
// after a pass's first raw sample and before its interruption re-sample.
type runLockRelease struct {
	faultfixture.BaseFaultInjector
	onRelease func()
}

func (r *runLockRelease) OnLockFileBarrier(string) error { return nil }

func (r *runLockRelease) OnLockParentDirBarrier(string) error { return nil }

func (r *runLockRelease) OnFlock(path string, operation int) error {
	if filepath.Base(path) == ".run.lock" && operation == unix.LOCK_UN && r.onRelease != nil {
		release := r.onRelease
		r.onRelease = nil
		release()
	}
	return nil
}

func resampleCatalog(t *testing.T) commonprovider.Catalog {
	t.Helper()
	catalog, err := commonprovider.NewCatalog(commonprovider.Registration{Description: providercontract.Description{
		ID: "fixture:test", SupportedOptions: []string{providercontract.OptionContinuation}, Continuation: providercontract.ContinuationNative,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

// A runner that never started and whose lifetime closed is interrupted (#246).
// When the interruption's raw re-sample hits a concrete evidence fault, that
// fault is the collect result and no continuation offer rides along with it.
func TestCollectResampleFaultCarriesNoContinuation(t *testing.T) {
	for _, faulted := range []bool{false, true} {
		store, td, _ := testsupport.NewAppTestTask(t, false)
		lifetimefixture.RecordRecoverableLifetime(t, td, lifetimefixture.ClosureOrderBoot)
		lifetimefixture.CloseRunnerLifetime(t, td)
		injector := &runLockRelease{}
		if faulted {
			injector.onRelease = func() {
				// A directory where the stream belongs is an evidence fault.
				if err := os.MkdirAll(filepath.Join(td.Dir, "raw", "stdout"), 0o700); err != nil {
					t.Error(err)
				}
			}
		}
		store.SetFaultInjector(injector)

		observed, err := CollectContext(t.Context(), store.Root, td, CollectionOptions{Catalog: resampleCatalog(t)})
		store.SetFaultInjector(nil)
		if !faulted {
			// Paired control: the same closure, unfaulted, is an interruption.
			if err != nil || !observed.Interrupted() {
				t.Fatalf("unfaulted closed lifetime: interrupted=%t err=%v", observed.Interrupted(), err)
			}
			continue
		}
		if injector.onRelease != nil {
			t.Fatal("the lease probe did not run between the two raw samples")
		}
		if err == nil || observed.Continuation != nil {
			t.Fatalf("re-sample fault: err=%v continuation=%+v, want the fault without an offer", err, observed.Continuation)
		}
	}
}
