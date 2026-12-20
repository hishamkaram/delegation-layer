package identity

import (
	"fmt"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxevent "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/event"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// ObserveRecord is the corrected live identity path. It receives a scoped
// random-access record view, validates only the thread authority fields, and
// never retains the record or imposes the historical line-size bound.
func (o *identityObserver) ObserveRecord(value providerjson.Value) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return o.callback
	}
	if o.callback != nil {
		return o.callback
	}
	typeFields, err := value.Object("type")
	if err != nil {
		return err
	}
	typeName, err := streamfield.RequiredString(typeFields, "type", streamfield.MaxItemTypeBytes)
	if err != nil {
		return err
	}
	if typeName != cxevent.ThreadStarted {
		return nil
	}
	if o.seen {
		return fmt.Errorf("%w: duplicate Codex thread.started identity", taskfault.ErrIdentityMismatch)
	}
	fields, err := value.Object("thread_id")
	if err != nil {
		return err
	}
	threadID, err := streamfield.RequiredString(fields, "thread_id", streamfield.MaxItemIDBytes)
	if err != nil || !cxcontract.ValidThreadID(threadID) {
		return fmt.Errorf("%w: invalid Codex thread.started identity", taskfault.ErrIdentityMismatch)
	}
	o.seen = true
	o.threadID = threadID
	if !MatchesExpectation(o.expected, threadID) {
		return nil
	}
	o.callback = o.record(tasksession.SessionIdentity{Provider: o.provider, ConversationID: threadID})
	return o.callback
}

var _ exectransport.RecordIdentityObserver = (*identityObserver)(nil)
