package logdescriptor_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"
)

func TestLogDescriptorsDistinguishLiveBytesFromSealedIdentity(t *testing.T) {
	fixtureStore := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	descriptors, err := td.LogDescriptors()
	testassert.Must(t, err)
	checkLogDescriptors(t, td, descriptors, false, false)
	permit := executionfixture.Consume(t, td.PrepareStart)
	writer, err := td.OpenRawWriter("stdout")
	testassert.Must(t, err)
	_, err = writer.Write([]byte("answer\n"))
	testassert.Must(t, err)
	descriptors, err = td.LogDescriptors()
	testassert.Must(t, err)
	checkLogDescriptors(t, td, descriptors, true, false)
	testassert.Must(t, writer.Close())
	_, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	descriptors, err = td.LogDescriptors()
	testassert.Must(t, err)
	checkLogDescriptors(t, td, descriptors, true, true)
	for _, descriptor := range descriptors {
		data := testfiles.Read(t, descriptor.Path)
		if descriptor.Size == nil || *descriptor.Size != int64(len(data)) || descriptor.SHA256 != taskdigest.ComputeSHA256(data) {
			t.Fatal("sealed descriptor does not match exact raw bytes")
		}
	}
	executionfixture.Collect(t, td.Collect)
	// Historical winner validation already tolerates an absent seal receipt.
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "provider.exit")))
	descriptors, err = td.LogDescriptors()
	testassert.Must(t, err)
	checkLogDescriptors(t, td, descriptors, true, true)
	testfiles.Write(t, filepath.Join(td.Dir, "raw", "stdout"), []byte("damaged"))
	if _, err = td.LogDescriptors(); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("damaged raw stream described as sealed: %v", err)
	}
}

func checkLogDescriptors(t *testing.T, td *taskdir.TaskDir, descriptors []logdescriptor.LogDescriptor, available, sealed bool) {
	t.Helper()
	if len(descriptors) != 2 {
		t.Fatalf("unexpected stream count: %d", len(descriptors))
	}
	for i, name := range []string{"stderr", "stdout"} {
		descriptor := descriptors[i]
		if descriptor.Path != filepath.Join(td.Dir, "raw", name) || descriptor.Available != available || descriptor.Sealed != sealed {
			t.Fatalf("wrong stream descriptor: %+v", descriptor)
		}
		if !sealed && (descriptor.Size != nil || descriptor.SHA256 != "") {
			t.Fatalf("live bytes acquired final identity: %+v", descriptor)
		}
	}
}
