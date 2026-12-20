package identityfixture

import (
	"strings"
	"testing"

	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

type claudeRecordObserver interface {
	ObserveRecord(providerjson.Value) error
	Complete() error
}

func New(t *testing.T, record func(tasksession.SessionIdentity) error) claudeRecordObserver {
	t.Helper()
	observer, err := clidentity.NewIdentityObserver(clsessionfixture.RootID, clsessionfixture.TaskID, tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}, record)
	if err != nil {
		t.Fatal(err)
	}
	recordObserver, ok := observer.(claudeRecordObserver)
	if !ok {
		t.Fatal("Claude observer does not observe records")
	}
	return recordObserver
}

func Observe(observer claudeRecordObserver, line string) error {
	return observer.ObserveRecord(providerjson.Value{Reader: strings.NewReader(line), End: int64(len(line))})
}
