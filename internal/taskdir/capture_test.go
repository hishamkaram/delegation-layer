package taskdir

import (
	"errors"
	"io"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

type failedCaptureReader struct{ sent bool }

func (r *failedCaptureReader) Read(p []byte) (int, error) {
	if r.sent {
		return 0, io.EOF
	}
	r.sent = true
	return copy(p, []byte("truncated answer")), errors.New("source capture failed")
}

func TestSourceCaptureFailurePreventsSeal(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	p := executionfixture.Consume(t, td.PrepareStart)
	defer func() { testassert.Must(t, p.Release()) }()
	if err := td.WriteRawFrom(&failedCaptureReader{}, nil); err == nil {
		t.Fatal("source read failure missing")
	}
	seal, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	if seal != nil || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("source failure allowed sealing: %+v %v", seal, err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.exit"))
}

func TestRawFailurePreventsSeal(t *testing.T) {
	for _, kind := range []string{"raw-write", "raw-barrier", "raw-close", "raw-directory"} {
		t.Run(kind, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			p := executionfixture.Consume(t, td.PrepareStart)
			defer func() { testassert.Must(t, p.Release()) }()
			s.SetFaultInjector(stagefixture.Track("", kind))
			writeErr := td.WriteRawFiles("answer", "")
			if kind == "raw-directory" {
				testassert.Must(t, writeErr)
			} else {
				if writeErr == nil {
					t.Fatal("raw failure hidden")
				}
				s.SetFaultInjector(nil)
			}
			seal, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
			if err == nil || seal != nil {
				t.Fatal("failed capture sealed")
			}
			testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.exit"))
		})
	}
}

// An output artifact whose import could not be proven durable is uncertain,
// not an evidence fault: the bytes were copied, only their proof failed.
func TestImportOutputArtifactsUnprovenImportIsNoEvidenceFault(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := launchOutputTask(t, s)
	permit, arguments := startAndPrepareLaunch(t, td, []string{"provider", ""})
	defer func() { testassert.Must(t, permit.Release()) }()
	writeNativeOutput(t, arguments[1], []byte("native output"))
	fault := &prooffixture.WinnerFault{}
	s.SetFaultInjector(fault)
	err := td.ImportOutputArtifacts()
	s.SetFaultInjector(nil)
	if fault.Acknowledgements() == 0 {
		t.Fatal("import issued no post-link proof")
	}
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unproven import = %v; want uncertain durability, not an evidence fault", err)
	}
}
