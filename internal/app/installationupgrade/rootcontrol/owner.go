// Package rootcontrol ties an installation participant to the pinned Native
// root and its existing supervisor. It never starts a fresh root to upgrade it.
package rootcontrol

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"

	"github.com/hishamkaram/delegation-layer/internal/app/upgradejournal"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/strayfile"
)

type Subject struct {
	Path  string `json:"path"`
	Token string `json:"token,omitempty"`
}

type Runtime struct {
	Registry predicate.Registry
	Control  func(string, string) supervisorcontrol.ControlRuntime
}

var (
	ErrRootChanged = prooferr.NewVerdict("the saved installation root no longer matches")
	ErrMismatch    = errors.New("the root or its previous supervisor no longer matches the installation")
	ErrBlocked     = errors.New("a separate supervisor operation is already pending")
	ErrPending     = errors.New("the supervisor has not confirmed the requested upgrade step")
)

// Precreated and private installation directories that hold nothing, or only
// files of another program, have no supervisor. A missing root record in a
// populated directory remains an error.
func (r Runtime) store(ctx context.Context, root string) (*taskdir.Store, bool, error) {
	s, empty, err := upgradejournal.OpenStore(ctx, root, r.Registry, true)
	if !task.RecordAbsent(err) {
		return s, empty, err
	}
	dir, openErr := os.Open(root)
	if openErr != nil {
		return nil, false, errors.Join(err, openErr)
	}
	names, readErr := dir.Readdirnames(-1)
	unused := readErr == nil && len(strayfile.Drop(dir, names)) == 0
	closeErr := dir.Close()
	if unused {
		return nil, true, closeErr
	}
	return nil, false, errors.Join(err, readErr, closeErr)
}

// Previous resolves the selected installation. For the first managed
// package on a preexisting root, the old private binding is authoritative.
func (r Runtime) Previous(ctx context.Context, i activation.Installation, root string) (result selector.Layout, resultErr error) {
	current, err := selector.Inspect(i)
	if err != nil || current.Previous != "" || i.Channel == "shell" {
		return current, err
	}
	s, empty, err := r.store(ctx, root)
	if err != nil || empty {
		return current, err
	}
	defer func() { resultErr = errors.Join(resultErr, s.Close()) }()
	binding, found, err := bindingrecord.Read(root)
	if err != nil || !found {
		return current, errors.Join(ErrMismatch, err)
	}
	old, err := selector.Legacy(i, binding.ClientExecutable, binding.DaemonExecutable)
	if err != nil {
		return current, errors.Join(ErrMismatch, err)
	}
	return old, nil
}

func (r Runtime) Inspect(ctx context.Context, root, previous string) (result Subject, resultErr error) {
	s, empty, err := r.store(ctx, root)
	if err != nil || empty {
		return Subject{Path: root}, err
	}
	defer func() { resultErr = errors.Join(resultErr, s.Close()) }()
	_, active, err := upgradejournal.Active(ctx, s)
	if err != nil {
		return Subject{}, rootFailure(err)
	}
	if active {
		return Subject{}, ErrBlocked
	}
	binding, found, err := bindingrecord.Read(root)
	if err != nil || !found || previous == "" {
		return Subject{}, errors.Join(ErrMismatch, err)
	}
	client, err := filepath.EvalSymlinks(filepath.Join(previous, "pueue"))
	if err != nil || binding.ClientExecutable != client || binding.DaemonExecutable != filepath.Join(filepath.Dir(client), "pueued") {
		return Subject{}, errors.Join(ErrMismatch, err)
	}
	token, err := s.RootTokenContext(ctx)
	return Subject{Path: root, Token: token}, rootFailure(err)
}

// Check reobserves a retained supervisor root without opening the supervisor
// or its maintenance lock. Open repeats the check before each active step.
func (r Runtime) Check(ctx context.Context, subject Subject) error {
	if subject.Token == "" {
		return nil
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, subject.Path, r.Registry)
	if err != nil {
		return err
	}
	observed, err := reader.InspectConnectorContext(ctx, "")
	return errors.Join(subject.match(observed.RootToken, err), reader.Close())
}

func rootFailure(err error) error {
	if prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) {
		return prooferr.Classify(ErrRootChanged, err)
	}
	return err
}

func (s Subject) match(token string, err error) error {
	if err != nil {
		return rootFailure(err)
	}
	if token == "" || s.Token == "" {
		return ErrMismatch
	}
	if token != s.Token {
		return ErrRootChanged
	}
	return nil
}

func (r Runtime) Open(ctx context.Context, subject Subject) (*taskdir.Store, error) {
	s, empty, err := r.store(ctx, subject.Path)
	if err != nil {
		return nil, err
	}
	if empty {
		if subject.Token != "" {
			return nil, ErrMismatch
		}
		return nil, nil
	}
	token, err := s.RootTokenContext(ctx)
	if err = subject.match(token, err); err != nil {
		return nil, errors.Join(ErrMismatch, err, s.Close())
	}
	return s, nil
}

// PreserveOrigin is a pre-pause step, never a fallback for a failed check.
func (r Runtime) PreserveOrigin(ctx context.Context, subject Subject) error {
	if subject.Token == "" {
		return ErrMismatch
	}
	s, err := r.Open(ctx, subject)
	if err != nil {
		return err
	}
	return errors.Join(rootFailure(s.PreserveUpgradeOriginContext(ctx, subject.Token)), s.Close())
}

type Request struct {
	Subject    Subject
	Directory  string
	Supervisor string
	Action     infraupgrade.UpgradeAction
	Operation  string
}

func (r Runtime) Apply(ctx context.Context, q Request) (out infraupgrade.UpgradeOutcome, resultErr error) {
	s, err := r.Open(ctx, q.Subject)
	if err != nil || s == nil {
		return out, err
	}
	defer func() { resultErr = errors.Join(resultErr, s.Close()) }()
	op, err := infraupgrade.ParseUpgradeOperationID(q.Operation)
	if err != nil {
		return out, err
	}
	if q.Action == infraupgrade.UpgradeAbandon {
		// Preparation may have failed before reaching this participant. An
		// unconfirmed begin cannot cross the restoration decision under the lease.
		found, checkErr := prepared(ctx, s, op)
		if checkErr != nil || !found {
			return out, checkErr
		}
	}
	req := infraupgrade.UpgradeRequest{Action: q.Action, OperationID: op}
	out, err = r.advance(ctx, s, q, req)
	if err != nil {
		return out, err
	}
	if out.Condition != infraupgrade.UpgradeOK || out.Report.OperationID != op {
		return out, ErrPending
	}
	if q.Action == infraupgrade.UpgradeAbandon && !out.Report.Abandoned {
		return out, ErrPending
	}
	if q.Action == infraupgrade.UpgradeComplete && !out.Report.Completed {
		return out, ErrPending
	}
	return out, nil
}

// A shutdown acknowledgment can precede the resident's Wait. Only repeat
// the same migration when the owner explicitly reports transient progress.
// Ambiguous transport, joined cleanup errors and uncertain starts stop here.
func (r Runtime) advance(parent context.Context, s *taskdir.Store, q Request, req infraupgrade.UpgradeRequest) (infraupgrade.UpgradeOutcome, error) {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	control := r.Control(q.Directory, q.Supervisor)
	if req.Action == infraupgrade.UpgradeBegin {
		// Refresh before the first possible cold Start. Coordinated actions
		// alone keep an existing helper, even when its runner differs.
		check, err := advanceRequest(ctx, s, control, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeStatus})
		if err != nil {
			return check, err
		}
		if check.Condition != infraupgrade.UpgradeOK {
			return check, ErrPending
		}
	}
	return advanceRequest(ctx, s, control, req)
}

func advanceRequest(ctx context.Context, s *taskdir.Store, control supervisorcontrol.ControlRuntime, req infraupgrade.UpgradeRequest) (infraupgrade.UpgradeOutcome, error) {
	for {
		out, err := control.UpgradeOwn(ctx, s, req, false)
		if err != nil || !canAdvance(req, out) {
			return out, err
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func canAdvance(req infraupgrade.UpgradeRequest, out infraupgrade.UpgradeOutcome) bool {
	// A new owner can publish its endpoint before finishing preflight.
	// Only poll a clean passive observation. Never repeat Begin.
	if req.Action == infraupgrade.UpgradeStatus {
		return out == (infraupgrade.UpgradeOutcome{
			Condition: infraupgrade.UpgradePending,
			Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPending},
		})
	}
	if out.Condition != infraupgrade.UpgradePending && out.Condition != infraupgrade.UpgradeBusy {
		return false
	}
	if out.Report.OperationID != "" && out.Report.OperationID != req.OperationID {
		return false
	}
	if req.Action == infraupgrade.UpgradeAbandon {
		return out.Report.OperationID == req.OperationID && out.Report.Phase == infraupgrade.UpgradeDraining &&
			(out.ReasonCode == "" || out.ReasonCode == "abandonment_pending")
	}
	if req.Action == infraupgrade.UpgradeComplete {
		return out.ReasonCode == "owner_refresh_busy" || waitingForMigration(req, out)
	}
	return req.Action == infraupgrade.UpgradeReadyCurrent && out.ReasonCode == "current_admission_busy"
}

func waitingForMigration(req infraupgrade.UpgradeRequest, out infraupgrade.UpgradeOutcome) bool {
	if out.Report.OperationID != req.OperationID || out.Report.Phase != infraupgrade.UpgradeMigrating {
		return false
	}
	return out.ReasonCode == "" || out.Condition == infraupgrade.UpgradePending && out.ReasonCode == "predecessor_wait_pending"
}

func prepared(ctx context.Context, s *taskdir.Store, op infraupgrade.UpgradeOperationID) (bool, error) {
	var found bool
	err := pueue.WithExistingBootstrapLockContext(ctx, s.Root, func(locked context.Context) error {
		var checkErr error
		found, checkErr = preparedLocked(locked, s, op)
		return checkErr
	})
	return found, err
}

func preparedLocked(ctx context.Context, s *taskdir.Store, op infraupgrade.UpgradeOperationID) (bool, error) {
	pin, err := s.PinRootContext(ctx)
	if err != nil {
		return false, err
	}
	observed, found, err := upgradeview.Observe(ctx, pin, upgradestate.UpgradeOperationID(op))
	if err != nil || !found {
		return false, err
	}
	if !observed.Coordinated || observed.Completed {
		return false, ErrMismatch
	}
	return true, nil
}
