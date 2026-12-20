package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestInfrastructurePassiveMissingJournal(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	reader := storefixture.ReadOnly(t, store.Root, OpenReadOnlyStoreContext)
	if _, err := reader.InfrastructureRecordNamesContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing journal: %v", err)
	}
	if _, err := reader.ReadInfrastructureRecordContext(t.Context(), "intent.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing record: %v", err)
	}
	if _, err := store.OpenInfrastructureContext(t.Context(), false); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("open missing journal: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(store.Root, infrastructureDirectory)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive access initialized journal: %v", err)
	}
	// An existing journal without an operation lock also remains untouched.
	testassert.Must(t, os.Mkdir(filepath.Join(store.Root, infrastructureDirectory), 0o700))
	names, err := reader.InfrastructureRecordNamesContext(t.Context())
	testassert.Must(t, err)
	if len(names) != 0 {
		t.Fatalf("passive enumeration created records: %v", names)
	}
	if _, err := os.Lstat(filepath.Join(store.Root, infrastructureDirectory, ".operation.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive access created lock: %v", err)
	}
}

func TestInfrastructureCreateOnceCanonicalRecords(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	control, err := store.OpenInfrastructureContext(t.Context(), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	record := controlfixture.Record{Request: "epoch-one"}
	created, err := control.PutContext(t.Context(), "intent.json", record)
	testassert.Must(t, err)
	if !created {
		t.Fatal("first record not created")
	}
	created, err = control.PutContext(t.Context(), "intent.json", record)
	testassert.Must(t, err)
	if created {
		t.Fatal("equivalent record recreated")
	}
	created, err = control.PutContext(t.Context(), "intent.json", controlfixture.Record{Request: "epoch-two"})
	if created || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("conflicting record: created=%v error=%v", created, err)
	}
	reader := storefixture.ReadOnly(t, store.Root, OpenReadOnlyStoreContext)
	data, err := reader.ReadInfrastructureRecordContext(t.Context(), "intent.json")
	testassert.Must(t, err)
	expected, err := controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	if string(data) != string(expected) {
		t.Fatalf("canonical winner changed: %q", data)
	}
}

func TestInfrastructurePassiveReadBoundaries(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	control, err := store.OpenInfrastructureContext(t.Context(), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	reader := storefixture.ReadOnly(t, store.Root, OpenReadOnlyStoreContext)
	base := filepath.Join(store.Root, infrastructureDirectory)
	testassert.Must(t, os.WriteFile(filepath.Join(base, "oversize.json"), make([]byte, controlrecord.MaxControlRecordSize+1), 0o600))
	testassert.Must(t, os.Mkdir(filepath.Join(base, "directory.json"), 0o700))
	outside := filepath.Join(store.Root, "outside.json")
	testassert.Must(t, os.WriteFile(outside, []byte("outside"), 0o600))
	testassert.Must(t, os.Symlink(outside, filepath.Join(base, "symlink.json")))
	for _, name := range []string{"oversize.json", "directory.json", "symlink.json", "../outside.json"} {
		if _, err := reader.ReadInfrastructureRecordContext(t.Context(), name); err == nil || errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s accepted or misclassified missing: %v", name, err)
		}
	}
	if _, err := reader.ReadInfrastructureRecordContext(t.Context(), "missing.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing record: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := reader.InfrastructureRecordNamesContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("enumeration cancellation: %v", err)
	}
	if _, err := reader.ReadInfrastructureRecordContext(ctx, "missing.json"); !errors.Is(err, context.Canceled) {
		t.Fatalf("read cancellation: %v", err)
	}
	if _, err := store.OpenInfrastructureContext(ctx, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("open cancellation: %v", err)
	}
	testassert.Must(t, reader.Close())
	if _, err := reader.InfrastructureRecordNamesContext(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed enumeration: %v", err)
	}
	if _, err := reader.ReadInfrastructureRecordContext(t.Context(), "missing.json"); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed read: %v", err)
	}
	testassert.Must(t, control.Close())
	if _, err := control.PutContext(t.Context(), "closed.json", controlfixture.Record{}); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed write: %v", err)
	}
}

func TestInfrastructureReadsStayAtPinnedRoot(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	control, err := store.OpenInfrastructureContext(t.Context(), true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	_, err = control.PutContext(t.Context(), "intent.json", controlfixture.Record{Request: "original"})
	testassert.Must(t, err)
	reader := storefixture.ReadOnly(t, store.Root, OpenReadOnlyStoreContext)
	retained := store.Root + "-retained"
	testassert.Must(t, os.Rename(store.Root, retained))
	// The renamed root remains under testStore's temporary parent, whose cleanup
	// runs after the reader, control directory and store are closed.
	replacement := filepath.Join(store.Root, infrastructureDirectory)
	testassert.Must(t, os.MkdirAll(replacement, 0o700))
	testassert.Must(t, os.WriteFile(filepath.Join(replacement, "replacement.json"), []byte("replacement"), 0o600))
	names, err := reader.InfrastructureRecordNamesContext(t.Context())
	testassert.Must(t, err)
	if !slices.Contains(names, "intent.json") || slices.Contains(names, "replacement.json") {
		t.Fatalf("read retargeted: %v", names)
	}
	data, err := reader.ReadInfrastructureRecordContext(t.Context(), "intent.json")
	testassert.Must(t, err)
	if string(data) != "{\"request\":\"original\"}\n" {
		t.Fatalf("read retargeted: %q", data)
	}
}
