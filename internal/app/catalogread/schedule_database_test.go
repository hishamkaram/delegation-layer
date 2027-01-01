package catalogread_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

const (
	unsafeDatabase  = ".scheduler must be a directory that belongs to you with mode 0700, and its schedules.sqlite a regular file that belongs to you with mode 0600"
	foreignDatabase = "is not a Delegate schedule database, or it is damaged"
)

// The storage knows what is wrong with the schedule database. Each command that
// reads it repeats that finding, and never the guess of a shared error code.
func TestAnUnusableScheduleDatabaseSaysWhatIsWrong(t *testing.T) {
	for name, test := range map[string]struct {
		harm               func(t *testing.T, folder, database string)
		query, read, cause string
		want               string
	}{
		"random bytes": {
			func(t *testing.T, _, database string) {
				replace(t, database, func([]byte) []byte { return bytes.Repeat([]byte("noise"), 2000) })
			},
			"unsupported_schema", "unsupported_feature", "scheduler_incompatible", foreignDatabase,
		},
		"cut short": {
			func(t *testing.T, _, database string) {
				replace(t, database, func(data []byte) []byte { return data[:12] })
			},
			"unsupported_schema", "unsupported_feature", "scheduler_observation_incomplete", foreignDatabase,
		},
		"open to others": {
			func(t *testing.T, _, database string) { chmod(t, database, 0o644) },
			"invalid_evidence", "task_evidence_invalid", "scheduler_incompatible", unsafeDatabase,
		},
		"closed file": {
			func(t *testing.T, _, database string) { chmod(t, database, 0) },
			"invalid_evidence", "task_evidence_invalid", "scheduler_incompatible", unsafeDatabase,
		},
		"closed folder": {
			func(t *testing.T, folder, _ string) { chmod(t, folder, 0) },
			"invalid_evidence", "task_evidence_invalid", "scheduler_incompatible", unsafeDatabase,
		},
		"newer schema": {
			func(t *testing.T, _, database string) {
				// SQLite defines bytes 60 to 63 of its header as the user version.
				replace(t, database, func(data []byte) []byte { binary.BigEndian.PutUint32(data[60:], 99); return data })
			},
			"unsupported_schema", "unsupported_feature", "scheduler_newer_schema", "The schedule database has a newer format than this Delegate version knows.",
		},
		"other journal mode": {
			func(t *testing.T, _, database string) {
				replace(t, database, func(data []byte) []byte { data[18], data[19] = 2, 2; return data })
			},
			"unsupported_schema", "unsupported_feature", "scheduler_incompatible", "does not use the journal mode that Delegate needs",
		},
		"damaged pages": {
			func(t *testing.T, _, database string) {
				// The first page keeps its header; every other page is noise.
				replace(t, database, func(data []byte) []byte {
					page := int(binary.BigEndian.Uint16(data[16:]))
					return append(data[:page], bytes.Repeat([]byte{0xff}, len(data)-page)...)
				})
			},
			"invalid_evidence", "task_evidence_invalid", "scheduler_observation_incomplete", "The schedule database is damaged.",
		},
		"database of another root": {
			func(t *testing.T, _, database string) {
				other, _, _ := schedulefixture.New(t)
				data, err := os.ReadFile(filepath.Join(other, ".scheduler", "schedules.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				replace(t, database, func([]byte) []byte { return data })
			},
			"identity_mismatch", "task_evidence_invalid", "scheduler_incompatible", "belongs to another state root. Check --root",
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, _, _ := schedulefixture.New(t)
			guard := enableNativeReadRoot(t, root)
			folder := filepath.Join(root, ".scheduler")
			test.harm(t, folder, filepath.Join(folder, "schedules.sqlite"))
			listed, code, _ := schedulefixture.Run(t, app.Run, root, "list")
			if code != 1 || listed.ScheduleQueryError == nil || listed.ScheduleQueryError.Code != test.query || !strings.Contains(listed.Error, test.want) {
				t.Errorf("schedule list: exit %d, %+v, %q", code, listed.ScheduleQueryError, listed.Error)
			}
			read := refusedNativeRead(t, root, guard, taskread.Schedules, taskread.CatalogRequest{}, app.Dependencies{})
			if string(read.Failure.Code) != test.read || read.Failure.ReasonCode != test.cause || !strings.Contains(read.Error, test.want) {
				t.Errorf("native-read: %+v, %q", *read.Failure, read.Error)
			}
			if strings.Contains(listed.Error+read.Error, root) {
				t.Errorf("an answer shows the path: %q %q", listed.Error, read.Error)
			}
		})
	}
}

func replace(t *testing.T, path string, change func([]byte) []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err = errors.Join(err, os.WriteFile(path, change(data), 0o600)); err != nil {
		t.Fatal(err)
	}
}

// chmod changes the mode of path and lets the test remove it afterwards.
func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(path, 0o700); err != nil {
			t.Error(err)
		}
	})
}
