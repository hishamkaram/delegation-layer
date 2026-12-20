package taskinput_test

import (
	"os"
	"reflect"
	"testing"
	"time"

	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskinput"
)

func TestTaskNormalizationIsTransactional(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	req, _, _ := taskfixture.Input(t, s.RootID)
	req.Mode = ""
	req.RequestedConfig = taskrequest.TaskConfig{Budget: "1m"}
	req.BudgetNanos = 0
	old := *req
	testassert.Must(t, os.Remove(req.CanonicalCwd))
	if err := taskinput.NormalizeTaskRecord(s.Root, req); err == nil {
		t.Fatal("missing workspace normalized")
	}
	if !reflect.DeepEqual(old, *req) {
		t.Fatal("failed normalization changed caller")
	}
	testassert.Must(t, os.Mkdir(req.CanonicalCwd, 0o700))
	testassert.Must(t, taskinput.NormalizeTaskRecord(s.Root, req))
	if req.Mode != "read-only" || req.RequestedConfig.Permission != req.Mode || req.BudgetNanos != int64(time.Minute) {
		t.Fatal("normalization lost permission defaults or the explicit budget")
	}
	testassert.Must(t, taskspec.ValidateTaskRecord(req))
}
