package claimrecord_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/testutil/journaltest"
	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// A claim replay finds a guard the first claim may have linked before a
// failed barrier. It is classified as already consumed only once the guard is
// proven; a failed proof is uncertain durability and yields no permit.
func TestClaimReplayIsClassifiedOnlyOverAProvenGuard(t *testing.T) {
	t.Run("submission", func(t *testing.T) {
		store, request, binding := opfixture.New(t)
		op, err := opjournal.OpenOperation(store, request, binding, time.Unix(100, 0).UTC())
		opfixture.Must(t, err)
		t.Cleanup(func() { opfixture.Must(t, op.Close()) })
		_, err = op.ClaimSubmission(time.Unix(101, 0).UTC())
		opfixture.Must(t, err)
		journaltest.RequireProvenReplay(t, store, filepath.Join(store.Root, "inspections", request.TaskID), task.ErrAlreadySubmitted, func() (bool, error) {
			permit, claimErr := op.ClaimSubmission(time.Unix(102, 0).UTC())
			return permit != nil, claimErr
		})
	})
	t.Run("start", func(t *testing.T) {
		store, request, binding := opfixture.New(t)
		op, err := opjournal.OpenOperation(store, request, binding, time.Unix(100, 0).UTC())
		opfixture.Must(t, err)
		t.Cleanup(func() { opfixture.Must(t, op.Close()) })
		_, err = op.ClaimStart(time.Unix(101, 0).UTC())
		opfixture.Must(t, err)
		journaltest.RequireProvenReplay(t, store, filepath.Join(store.Root, "inspections", request.TaskID), task.ErrAlreadyStarted, func() (bool, error) {
			permit, claimErr := op.ClaimStart(time.Unix(102, 0).UTC())
			return permit != nil, claimErr
		})
	})
}
