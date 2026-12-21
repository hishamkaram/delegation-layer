package taskdir

import (
	"bytes"
	"io"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"golang.org/x/sys/unix"
)

func TestControlCeilingDoesNotLimitBrief(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	req, meta, _ := taskfixture.Input(t, s.RootID)
	brief := bytes.Repeat([]byte("b"), controlrecord.MaxControlRecordSize+128)
	req.BriefLength = int64(len(brief))
	req.BriefSHA256 = taskdigest.ComputeSHA256(brief)
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	defer storefixture.Close(t, td)
	if !bytes.Equal(brief, testfiles.Read(t, filepath.Join(td.Dir, "brief.md"))) {
		t.Fatal("brief was capped by control ceiling")
	}
}

func TestBriefExecutionDescriptorIsReadonlyAndExact(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	f, err := td.OpenBriefForExecution()
	testassert.Must(t, err)
	flags, err := unix.FcntlInt(f.Fd(), unix.F_GETFL, 0)
	testassert.Must(t, err)
	if flags&unix.O_ACCMODE != unix.O_RDONLY {
		t.Fatal("brief descriptor writable")
	}
	data, err := io.ReadAll(f)
	testassert.Must(t, err)
	if !bytes.Equal(data, []byte("hello brief")) {
		t.Fatalf("brief bytes %q", data)
	}
	if _, err = f.Write([]byte("changed")); err == nil {
		t.Fatal("read-only brief accepted write")
	}
	testassert.Must(t, f.Close())
	testfiles.Write(t, filepath.Join(td.Dir, "brief.md"), []byte("changed"))
	if f, err = td.OpenBriefForExecution(); err == nil {
		testassert.Must(t, f.Close())
		t.Fatal("changed brief exposed")
	}
}
