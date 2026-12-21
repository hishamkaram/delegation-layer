package indexrecord_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func TestIndexMetadataIsNarrowAndDistinguishesPartialAdmission(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	reader := storefixture.ReadOnly(t, store.Root, taskdir.OpenReadOnlyStoreContext)
	// Metadata search does not read content or claim prepared-set validity.
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "brief.md")))
	value, err := reader.ReadTaskIndexMetadata(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if value.TaskID != td.TaskID || value.Provider != "fixture:test" || !value.CreatedAtKnown || value.RequestDigest == "" || value.MetadataDigest == "" {
		t.Fatalf("lost validated metadata: %+v", value)
	}
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "meta.json")))
	partial, err := reader.ReadTaskIndexMetadata(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if partial.CreatedAtKnown || partial.MetadataDigest != "" || partial.RequestDigest != value.RequestDigest {
		t.Fatalf("partial admission fabricated creation time: %+v", partial)
	}
	for _, name := range []string{"brief.md", "meta.json", "submit.json", "provider.start"} {
		if _, err = os.Lstat(filepath.Join(td.Dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("metadata observation repaired %s: %v", name, err)
		}
	}
}

func TestIndexMetadataValidatesRecordBindingAndRejectsSymlinks(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	reader := storefixture.ReadOnly(t, store.Root, taskdir.OpenReadOnlyStoreContext)
	metaPath := filepath.Join(td.Dir, "meta.json")
	data := testfiles.Read(t, metaPath)
	var meta taskmeta.MetaRecord
	testassert.Must(t, controlrecord.DecodeStrict(data, &meta))
	meta.TaskID = strings.Repeat("a", 32)
	changed, err := controlrecord.MarshalCanonical(meta)
	testassert.Must(t, err)
	testfiles.Write(t, metaPath, changed)
	if _, err = reader.ReadTaskIndexMetadata(t.Context(), td.TaskID); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("foreign metadata accepted: %v", err)
	}
	testassert.Must(t, os.Remove(metaPath))
	other := filepath.Join(t.TempDir(), "metadata")
	testassert.Must(t, os.WriteFile(other, data, 0o600))
	testassert.Must(t, os.Symlink(other, metaPath))
	if _, err = reader.ReadTaskIndexMetadata(t.Context(), td.TaskID); err == nil {
		t.Fatal("followed metadata symlink")
	}
}
