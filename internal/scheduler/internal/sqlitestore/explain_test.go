package sqlitestore

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// SQLite must undo an interrupted change before anybody reads the database. A
// read-only open says so, and the writer that it names repairs the database.
func TestAnInterruptedChangeIsNotAMatterOfPermissions(t *testing.T) {
	_, root := initializedStore(t)
	conn := rawConn(t, DatabasePath(root))
	rawExec(t, conn, "PRAGMA cache_size=1", "BEGIN IMMEDIATE", "CREATE TABLE filler(x)",
		"WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<2000) INSERT INTO filler SELECT randomblob(500) FROM n")
	crashed := newRoot(t)
	for _, suffix := range []string{"", "-journal"} {
		data, err := os.ReadFile(DatabasePath(root) + suffix)
		if err = errors.Join(err, os.WriteFile(DatabasePath(crashed)+suffix, data, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	rawExec(t, conn, "ROLLBACK")
	if _, err := OpenReadOnly(t.Context(), crashed, testRootID); !errors.Is(err, fs.ErrPermission) || !strings.Contains(Explain(err), "delegate scheduler serve") {
		t.Fatalf("read before the repair: %v, %q", err, Explain(err))
	}
	for _, open := range []func() (*Store, error){
		func() (*Store, error) { return Open(t.Context(), crashed, testRootID) },
		func() (*Store, error) { return OpenReadOnly(t.Context(), crashed, testRootID) },
	} {
		store, err := open()
		if err != nil {
			t.Fatal(err)
		}
		if err = store.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// A finding explains an error only when nothing else went wrong.
func TestAFindingBesideAnotherFaultExplainsNothing(t *testing.T) {
	for _, finding := range []error{errNotInitialized, errForeignDatabase, errNewerSchema, errJournalMode, errSchemaMismatch, errRootMismatch, errUnsafeFile, errConnectionConfig} {
		if Explain(finding) == "" {
			t.Errorf("%v has no explanation", finding)
		}
		if text := Explain(errors.Join(finding, unix.EIO)); text != "" {
			t.Errorf("%v hides a fault: %q", finding, text)
		}
	}
	if Explain(unix.EACCES) != "" || Explain(nil) != "" {
		t.Error("an unknown error was explained")
	}
}
