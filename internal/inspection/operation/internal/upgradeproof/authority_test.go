package upgradeproof_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/prooffault"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// errInjectedAbsentProof is a failed proof whose cause also carries an
// absence, as a barrier on a directory that vanished meanwhile reports.
var errInjectedAbsentProof = errors.Join(errors.New("injected worker-upgrade proof failure"), os.ErrNotExist)

// Queue migration rewrites a managed worker on this answer, so a saved
// authorization that cannot be proven durable is uncertain, never a plain
// fault and never an absence that would let migration authorize afresh.
func TestManagedWorkerUpgradeAuthorizationKeepsAFailedProofUncertain(t *testing.T) {
	for name, cause := range map[string]error{
		"I/O failure":          errors.New("injected worker-upgrade proof failure"),
		"failure with absence": errInjectedAbsentProof,
	} {
		t.Run(name, func(t *testing.T) {
			store, op := opfixture.Open(t, opjournal.OpenOperation, taskmeta.RunnerOwnershipManaged)
			opfixture.Must(t, op.AuthorizeManagedWorkerUpgradeContext(context.Background()))
			dir := filepath.Join(store.Root, "inspections", op.Request().TaskID)
			store.SetFaultInjector(&prooffault.Directory{Dir: dir, Cause: cause})
			authorized, err := op.ManagedWorkerUpgradeAuthorizedContext(context.Background())
			store.SetFaultInjector(nil)
			if authorized || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("authorization over a failed proof = %v, %v; want uncertain durability, not an evidence fault", authorized, err)
			}
			if authorized, err = op.ManagedWorkerUpgradeAuthorizedContext(context.Background()); err != nil || !authorized {
				t.Fatalf("authorization after the proof recovered = %v, %v", authorized, err)
			}
		})
	}
}
