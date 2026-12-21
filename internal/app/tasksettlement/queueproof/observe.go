package queueproof

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationtarget"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	taskqueueidentity "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueidentity"
)

func Observe(ctx context.Context, store *taskdir.Store, td *taskdir.TaskDir, options pueue.Options, lookup func() installation.ExecutableLookup) (queue taskdisposition.OperatorDispositionQueue, resultErr error) {
	req, meta, spec, metaHash, err := td.PreparedIdentity()
	if err != nil {
		return queue, err
	}
	receipt, err := td.ReadSupervisorReceipt()
	if err != nil {
		admissionOnly, observeErr := td.ReadAdmissionOnlyContext(ctx)
		if observeErr != nil {
			return queue, errors.Join(err, observeErr)
		}
		if admissionOnly {
			return queue, &controlfact.ControlFactError{ResourceKind: "task", ResourceID: td.TaskID, FactKind: "evidence_record", Name: "supervisor.ref.json", ReasonCode: "admission_only_unlaunched", NextAction: "cancel_task", Cause: err}
		}
		return queue, err
	}
	if !supervisorroot.IsPrivateConfig(store.Root, receipt.ConfigPath) {
		return queue, fmt.Errorf("%w: settlement requires the task's private supervisor", taskfault.ErrIdentityMismatch)
	}
	options = supervisorenv.OptionsWithEnvironment(options, meta.Environment)
	client, err := pueue.ProbeSavedPrivateMaintenanceWithLock(ctx, store.Root, receipt.SupervisorRef(), options, func(context.Context) (string, string, error) {
		return migrationtarget.Pair(lookup())
	})
	if err != nil {
		return queue, err
	}
	if client == nil {
		return queue, fmt.Errorf("%w: the exact private supervisor is not observable", queueprotocol.ErrUnknown)
	}
	defer func() { resultErr = errors.Join(resultErr, client.CloseAfterPending(resultErr)) }()
	observed, err := client.Reconcile(ctx, taskqueueidentity.TaskIdentity(req, meta, spec, metaHash, receipt))
	if err != nil {
		return queue, err
	}
	if !observed.Matched || observed.State != queueprotocol.StateEnded || observed.NumericTaskID != receipt.NumericTaskID {
		return queue, fmt.Errorf("%w: settlement requires the exact ended queue row", taskfault.ErrIdentityMismatch)
	}
	return taskdisposition.OperatorDispositionQueue{NumericTaskID: observed.NumericTaskID, Label: receipt.Label, Ended: true}, nil
}
