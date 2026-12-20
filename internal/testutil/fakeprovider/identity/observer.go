package identity

import (
	"errors"
	"sync"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/framing"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/session"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/turn"
)

type identityObserver struct {
	mu       sync.Mutex
	parser   framing.Scanner
	callback error
}

// NewIdentityObserver builds a bounded, observation-only stdout parser.
func NewIdentityObserver(taskID string, expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
	if err := recordid.ValidateTaskID(taskID); err != nil {
		return nil, err
	}
	if expected.Required && !session.ValidID(expected.ID) {
		return nil, errors.New("required fixture session ID is invalid")
	}
	if record == nil {
		return nil, errors.New("nil fixture identity recorder")
	}
	state := turn.New(taskID, expected, nil, nil)
	o := &identityObserver{}
	o.parser = state.Scanner(func(identity tasksession.SessionIdentity) {
		if o.callback == nil {
			o.callback = record(identity)
		}
	})
	return o, nil
}

func (o *identityObserver) Observe(data []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.parser.Feed(data)
}

func (o *identityObserver) Complete() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.parser.Finish()
	return o.callback
}

var _ exectransport.IdentityObserver = (*identityObserver)(nil)
