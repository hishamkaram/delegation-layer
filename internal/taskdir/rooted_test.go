package taskdir

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func TestRootedRecordRefusal(t *testing.T) {
	for _, variant := range []string{"symlink", "mode", "fifo", "parent-symlink"} {
		t.Run(variant, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			_, meta, err := td.PreparedRecords()
			testassert.Must(t, err)
			path := filepath.Join(td.Dir, "meta.json")
			switch variant {
			case "symlink":
				external := filepath.Join(t.TempDir(), "meta")
				testfiles.Write(t, external, testfiles.Read(t, path))
				testassert.Must(t, os.Remove(path))
				testassert.Must(t, os.Symlink(external, path))
			case "mode":
				testassert.Must(t, os.Chmod(path, 0o666))
			case "fifo":
				testassert.Must(t, os.Remove(path))
				testassert.Must(t, makeFIFO(path))
			case "parent-symlink":
				moved := td.Dir + "-moved"
				testassert.Must(t, os.Rename(td.Dir, moved))
				testassert.Must(t, os.Symlink(moved, td.Dir))
			default:
				t.Fatal(variant)
			}
			if _, err = td.PrepareSubmission(meta.SupervisorConfig); err == nil {
				t.Fatal("unsafe record granted authority")
			}
			testfiles.RequireAbsent(t, filepath.Join(td.Dir, "submit.json"))
		})
	}
}

// TestReadDigestMatchesReadBytesBoundaries proves the digest reader keeps the
// rooted open, private-file, and bound outcomes of readBytes exactly.
func TestReadDigestMatchesReadBytesBoundaries(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, fixtureStore.RootID, fixtureStore.CreateTask)
	content := bytes.Repeat([]byte("r"), 64)
	regular := filepath.Join(td.Dir, "regular")
	testfiles.Write(t, regular, content)
	loose := filepath.Join(td.Dir, "loose")
	testfiles.Write(t, loose, content)
	testassert.Must(t, os.Chmod(loose, 0o644))
	testassert.Must(t, os.Symlink(regular, filepath.Join(td.Dir, "link")))
	testassert.Must(t, makeFIFO(filepath.Join(td.Dir, "fifo")))
	testassert.Must(t, os.Mkdir(filepath.Join(td.Dir, "directory"), 0o700))
	testassert.Must(t, os.Symlink(td.Dir, filepath.Join(td.Dir, "parent")))
	// A nil want with fails set requires an identical failure whose errno is
	// platform-specific, such as a refused symlink leaf or parent.
	cases := []struct {
		name  string
		limit int64
		fails bool
		want  error
	}{
		{"regular", 64, false, nil},
		{"regular", 63, true, controlrecord.ErrControlRecordTooBig},
		{"missing", 64, true, os.ErrNotExist},
		{"loose", 64, true, task.ErrEvidenceFault},
		{"link", 64, true, nil},
		{"fifo", 64, true, task.ErrEvidenceFault},
		{"directory", 64, true, task.ErrEvidenceFault},
		{filepath.Join("parent", "regular"), 64, true, nil},
	}
	for _, tc := range cases {
		path := filepath.Join(td.Dir, tc.name)
		data, bytesErr := td.store.readBytes(path, tc.limit)
		digest, size, digestErr := td.store.readDigest(path, tc.limit)
		if !tc.fails {
			if bytesErr != nil || digestErr != nil || digest != taskdigest.ComputeSHA256(data) || size != int64(len(data)) {
				t.Fatalf("%s limit %d: bytes err=%v digest err=%v", tc.name, tc.limit, bytesErr, digestErr)
			}
			continue
		}
		if digestErr == nil || bytesErr == nil || tc.want != nil && !errors.Is(digestErr, tc.want) || digestErr.Error() != bytesErr.Error() {
			t.Fatalf("%s limit %d: digest err=%v, bytes err=%v, want %v", tc.name, tc.limit, digestErr, bytesErr, tc.want)
		}
	}
}
