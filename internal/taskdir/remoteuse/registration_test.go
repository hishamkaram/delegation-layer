package remoteuse_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/remotefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/remoteuse"
)

func registeredNames(t *testing.T, journal *taskdir.ControlDir) ([]string, error) {
	t.Helper()
	var names []string
	err := journal.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		var err error
		names, err = tx.RecordNames()
		return err
	})
	if err != nil {
		return nil, err
	}
	return names, nil
}

func TestRemoteUseProtectsPreparationAndRegistersBeforeConsumer(t *testing.T) {
	owner := storefixture.Open(t, taskdir.InitStore)
	request := remotefixture.Prepare(t, owner.Root, owner.RootID, owner.CreateTask)
	consumer := storefixture.Open(t, taskdir.InitStore)
	req, _, _ := taskfixture.Input(t, consumer.RootID)
	req.CanonicalCwd = request.CanonicalCwd
	use, err := consumer.BeginRemoteDataUse(t.Context(), *req)
	testassert.Must(t, err)
	if use == nil {
		t.Fatal("managed cwd was not protected")
	}
	t.Cleanup(func() { testassert.Must(t, use.Close()) })
	if lease, e := owner.AcquireRemoteByteUse(t.Context(), request.TaskID, false, true); !errors.Is(e, task.ErrLockBusy) {
		if lease != nil {
			testassert.Must(t, lease.Close())
		}
		t.Fatalf("exclusive lease passed preparation: %v", e)
	}
	testassert.Must(t, use.Register(t.Context()))
	testassert.Must(t, use.Register(t.Context()))
	testassert.Must(t, use.Close())
	journal, err := owner.OpenRemoteInputJournalContext(t.Context(), request.TaskID, false)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, journal.Close()) }()
	names, err := registeredNames(t, journal)
	testassert.Must(t, err)
	count := 0
	for _, name := range names {
		if strings.HasPrefix(name, "use-") {
			count++
			if len(name) != 61 {
				t.Fatal("invalid record name length", name)
			}
			var record remoteuse.Record
			testassert.Must(t, journal.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
				return tx.Read(name, &record)
			}))
			if record.Root != consumer.Root || record.RootID != consumer.RootID || record.TaskID != req.TaskID || record.Cwd != req.CanonicalCwd {
				t.Fatalf("wrong use: %+v", record)
			}
		}
	}
	if count != 1 {
		t.Fatal("non-idempotent use count", count)
	}
	lease, err := owner.AcquireRemoteByteUse(t.Context(), request.TaskID, false, true)
	testassert.Must(t, err)
	testassert.Must(t, lease.Close())
}

func TestRemoteUsePreparationRefusalLeavesNoUseAndRetirementFencesCreation(t *testing.T) {
	owner := storefixture.Open(t, taskdir.InitStore)
	request := remotefixture.Prepare(t, owner.Root, owner.RootID, owner.CreateTask)
	consumer := storefixture.Open(t, taskdir.InitStore)
	req, _, _ := taskfixture.Input(t, consumer.RootID)
	req.CanonicalCwd = request.CanonicalCwd
	use, err := consumer.BeginRemoteDataUse(t.Context(), *req)
	testassert.Must(t, err)
	testassert.Must(t, use.Close())
	journal, err := owner.OpenRemoteInputJournalContext(t.Context(), request.TaskID, false)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, journal.Close()) }()
	names, err := registeredNames(t, journal)
	testassert.Must(t, err)
	for _, name := range names {
		if strings.HasPrefix(name, "use-") {
			t.Fatal("preparation-only use persisted")
		}
	}
	_, err = journal.PutContext(t.Context(), "retirement.json", struct {
		Version int `json:"version"`
	}{1})
	testassert.Must(t, err)
	if use, e := consumer.BeginRemoteDataUse(t.Context(), *req); !errors.Is(e, taskdir.ErrRemoteDataRetired) || use != nil {
		if use != nil {
			testassert.Must(t, use.Close())
		}
		t.Fatalf("retired data acquired: %v", e)
	}
}
