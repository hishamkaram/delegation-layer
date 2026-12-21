package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestSchedulerHostReadDoesNotInitializeJournal(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	if _, err = reader.SchedulerHostRecordNamesContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing journal observation: %v", err)
	}
	if _, err = reader.ReadSchedulerHostRecordContext(t.Context(), "host.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing record observation: %v", err)
	}
	if _, err = os.Lstat(filepath.Join(store.Root, schedulerHostDirectory)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive observation initialized a journal: %v", err)
	}
}

func TestSchedulerHostExplicitRecoveryVerifiesExistingFenceOnly(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	control, err := store.OpenSchedulerHostContext(t.Context(), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	record := controlfixture.Record{Request: "stopped"}
	_, err = control.Put("stop.json", record)
	testassert.Must(t, err)
	data, err := controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	fault := &prooffixture.VerificationFault{}
	reader.store.faultInjector = fault
	testassert.Must(t, reader.VerifySchedulerHostRecordContext(t.Context(), "stop.json", data))
	directory := filepath.Join(store.Root, schedulerHostDirectory)
	prooffixture.AssertEvents(t, fault, []string{"directory:" + directory, "parent:" + store.Root})
	if err = reader.VerifySchedulerHostRecordContext(t.Context(), "missing.json", data); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing fence verification: %v", err)
	}
	if _, err = os.Lstat(filepath.Join(directory, "missing.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("verification created a missing fence: %v", err)
	}
	if err = reader.VerifySchedulerHostRecordContext(t.Context(), "stop.json", []byte("{}\n")); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("different fence accepted: %v", err)
	}
}

func TestSchedulerHostRecoveryPreservesBarrierFailure(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	control, err := store.OpenSchedulerHostContext(t.Context(), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	record := controlfixture.Record{Request: "stopped"}
	_, err = control.Put("stop.json", record)
	testassert.Must(t, err)
	data, err := controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	failure := errors.New("stop recovery directory barrier failed")
	reader.store.faultInjector = &prooffixture.VerificationFault{FailAt: "directory", Failure: failure}
	if err = reader.VerifySchedulerHostRecordContext(t.Context(), "stop.json", data); !errors.Is(err, failure) || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("recovery lost the durability failure or called it an evidence fault: %v", err)
	}
}

func TestSchedulerHostReadsUsePinnedRootAndRejectTraversal(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	control, err := store.OpenSchedulerHostContext(t.Context(), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	_, err = control.Put("host.json", controlfixture.Record{Request: "original"})
	testassert.Must(t, err)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	testassert.Must(t, os.Rename(store.Root, store.Root+"-retained"))
	testassert.Must(t, os.MkdirAll(filepath.Join(store.Root, schedulerHostDirectory), 0o700))
	testassert.Must(t, os.WriteFile(filepath.Join(store.Root, schedulerHostDirectory, "replacement.json"), []byte("{}"), 0o600))
	names, err := reader.SchedulerHostRecordNamesContext(t.Context())
	testassert.Must(t, err)
	if !slices.Contains(names, "host.json") || slices.Contains(names, "replacement.json") {
		t.Fatalf("read escaped the pinned root: %v", names)
	}
	data, err := reader.ReadSchedulerHostRecordContext(t.Context(), "host.json")
	testassert.Must(t, err)
	if string(data) != "{\"request\":\"original\"}\n" {
		t.Fatalf("record changed after root replacement: %q", data)
	}
	if _, err = reader.ReadSchedulerHostRecordContext(t.Context(), "../root.json"); err == nil {
		t.Fatal("record traversal accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = reader.SchedulerHostRecordNamesContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("read lost cancellation: %v", err)
	}
}
