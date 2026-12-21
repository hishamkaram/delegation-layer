package remotefixture

import (
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func Prepare[D io.Closer](t *testing.T, rootPath, rootID string, create func(string, *taskspec.TaskRecord, []byte, *taskmeta.MetaRecord) (D, error)) *taskspec.TaskRecord {
	t.Helper()
	req, meta, brief := taskfixture.Input(t, rootID)
	req.Remote = &taskremote.RemoteBinding{StorageLayout: 2, OriginRootID: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64), InputSHA256: strings.Repeat("c", 64)}
	root, err := remotedata.Open(2, rootPath, rootID, req.TaskID, remotedata.Inputs, true)
	testassert.Must(t, err)
	testassert.Must(t, root.Mkdir("workspace", 0o700))
	testassert.Must(t, root.Close())
	req.CanonicalCwd, err = remotedata.InputWorkspace(2, rootPath, rootID, req.TaskID)
	testassert.Must(t, err)
	td, err := create(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	return req
}
