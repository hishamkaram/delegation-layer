package workerchild

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/lifetimechannel"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	guardiancontainment "github.com/hishamkaram/delegation-layer/internal/guardian/containment"
	guardianlaunchgate "github.com/hishamkaram/delegation-layer/internal/guardian/launchgate"
	guardianclient "github.com/hishamkaram/delegation-layer/internal/guardian/workerclient"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"

	"github.com/hishamkaram/delegation-layer/internal/app/custody"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Child struct {
	control  *guardianclient.WorkerClient
	deadline time.Time
}

type lifetimeRegistrationReader interface {
	ReadLifetimeIntent() (*lifetimerecord.LifetimeIntentRecord, error)
	ReadLifetimeRegistration() (*lifetimerecord.LifetimeRegistrationRecord, error)
}

func OpenTask(parsed runnerargs.Values, td *taskdir.TaskDir) (*Child, error) {
	if !parsed.LifetimeChild || parsed.LifetimeFD < 3 || td == nil || parsed.TaskID != td.TaskID {
		return nil, task.ErrEvidenceFault
	}
	return Open(parsed, td)
}

func OpenInspection(parsed runnerargs.Values, operation *inspectionop.Operation) (*Child, error) {
	if !parsed.LifetimeChild || parsed.LifetimeFD < 3 || operation == nil || parsed.TaskID != operation.Request().IdentityID() {
		return nil, task.ErrEvidenceFault
	}
	return Open(parsed, operation)
}

func Open(parsed runnerargs.Values, records lifetimeRegistrationReader) (*Child, error) {
	registration, intent, err := ReadRecords(records)
	if err != nil {
		return nil, err
	}
	plan, err := lifetimeplan.NewPlan(lifetimebackend.Kind(intent.ScopeKind), lifetimebackend.Assurance(intent.Assurance), intent.ScopePlan)
	if err != nil {
		return nil, err
	}
	var deadline time.Time
	if !registration.Unlimited {
		deadline, err = time.Parse(time.RFC3339Nano, registration.Deadline)
		if err != nil {
			return nil, task.ErrEvidenceFault
		}
	}
	// Validate legacy cleanup coordinates before opening the scope or sending Hello.
	// They never select the provider executable or require a new placement.
	if err = custody.ValidateRegistration(registration); err != nil {
		return nil, err
	}
	bootID, err := bootid.Current()
	if err != nil || bootID != registration.BootID {
		return nil, prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	ref, err := lifetime.NewRef(lifetimebackend.Kind(registration.ScopeKind), lifetimebackend.Assurance(registration.Assurance), registration.ScopeID)
	if err != nil {
		return nil, err
	}
	scope, err := lifetime.OpenRegistered(plan, ref)
	if err != nil {
		return nil, err
	}
	conn, err := lifetimechannel.FromFD(parsed.LifetimeFD)
	if err != nil {
		return nil, errors.Join(err, guardiancontainment.ReleaseScopeUncanceled(context.Background(), scope))
	}
	runner, err := os.Executable()
	if err != nil {
		return nil, errors.Join(err, conn.Close(), guardiancontainment.ReleaseScopeUncanceled(context.Background(), scope))
	}
	client, err := guardianclient.NewWorkerClient(conn, scope, parsed.TaskID, deadline, guardianlaunchgate.NewLaunchGateFactory(runner))
	if err != nil {
		return nil, errors.Join(err, conn.Close(), guardiancontainment.ReleaseScopeUncanceled(context.Background(), scope))
	}
	return Bind(client, deadline), nil
}

// Bind associates an authenticated guardian session with its admitted deadline.
func Bind(client *guardianclient.WorkerClient, deadline time.Time) *Child {
	return &Child{control: client, deadline: deadline}
}

func ReadRecords(records lifetimeRegistrationReader) (*lifetimerecord.LifetimeRegistrationRecord, *lifetimerecord.LifetimeIntentRecord, error) {
	if records == nil {
		return nil, nil, task.ErrEvidenceFault
	}
	registration, err := records.ReadLifetimeRegistration()
	if err != nil {
		return nil, nil, err
	}
	if registration == nil {
		return nil, nil, task.ErrEvidenceFault
	}
	intent, err := records.ReadLifetimeIntent()
	if err != nil {
		return nil, nil, err
	}
	if intent == nil || !lifetimerecord.LifetimeIntentMatchesRegistration(intent, registration) {
		return nil, nil, taskfault.ErrIdentityMismatch
	}
	return registration, intent, nil
}

func (c *Child) Lifetime() execution.Lifetime {
	if c == nil {
		return nil
	}
	return c.control
}

func (c *Child) Deadline() time.Time {
	if c == nil {
		return time.Time{}
	}
	return c.deadline
}

func (c *Child) Close() error {
	if c == nil || c.control == nil {
		return nil
	}
	return c.control.Close()
}
