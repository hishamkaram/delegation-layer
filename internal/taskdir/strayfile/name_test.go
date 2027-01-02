package strayfile_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/strayfile"

	"golang.org/x/sys/unix"
)

// A name is foreign only when Delegate can never have written it. Everything
// that could be a record, a lock, a stage or a damaged copy of one is not.
func TestForeignNameNeverCoversAPossibleRecord(t *testing.T) {
	identity := strings.Repeat("0a", 16)
	for _, name := range []string{".DS_Store", "._.DS_Store", ".DS_STORE", ".other_program"} {
		if !strayfile.ForeignName(name) {
			t.Errorf("%q is a possible record, want foreign", name)
		}
		if recordcodec.ValidateName(name) == nil || recordcodec.ValidateName(name+".json") == nil {
			t.Errorf("%q is a valid record name", name)
		}
	}
	for _, name := range []string{
		"", ".", "..", "unexpected", "notes.txt", "DS_Store", "a_b",
		"task.json", ".task.json", ".TASK.JSON", ".provider.start", ".brief.md", ".raw", "._raw", ".localized",
		".admission.lock", ".run.lock", ".operation.lock", ".lifetime-owner.lock", ".lifetime-intent", ".lifetime_intent.json",
		".stage.bad.tmp", "stage.bad.tmp", ".private-record-bad", "._.private-record-bad", ".private-record-a_b", "._.task.json",
		identity + ".request.json", "." + identity, "._" + identity + ".request.json", "." + identity + "_copy", ".copy_" + strings.ToUpper(identity),
	} {
		if strayfile.ForeignName(name) {
			t.Errorf("%q is foreign, want a possible record", name)
		}
	}
}

// Only a regular file is foreign. A link, pipe or directory of the same name
// might lead to work, and an entry that is gone has no known type.
func TestForeignRequiresARegularFile(t *testing.T) {
	folder := t.TempDir()
	path := func(name string) string { return filepath.Join(folder, name) }
	for name, create := range map[string]func(string) error{
		".DS_Store":   func(path string) error { return os.WriteFile(path, []byte("stray"), 0o644) },
		".a_link":     func(path string) error { return os.Symlink(filepath.Join(folder, ".DS_Store"), path) },
		".a_pipe":     func(path string) error { return unix.Mkfifo(path, 0o600) },
		".a_folder":   func(path string) error { return os.Mkdir(path, 0o700) },
		"record.json": func(path string) error { return os.WriteFile(path, nil, 0o600) },
	} {
		if err := create(path(name)); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := os.Open(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := dir.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	kept := strayfile.Drop(dir, []string{".DS_Store", ".a_link", ".a_pipe", ".a_folder", ".gone_file", "record.json"})
	if want := []string{".a_link", ".a_pipe", ".a_folder", ".gone_file", "record.json"}; !slices.Equal(kept, want) {
		t.Fatalf("kept %q, want %q", kept, want)
	}
}
