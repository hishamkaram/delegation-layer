package resource

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitbinding"
)

// RecordSource durably records the committed source candidate before any Git
// ref or checkout side effect. It stores observations only; it never invokes
// Git or checks the filesystem.
func (r *Resource) RecordSource(ctx context.Context, source gitrepocontract.Source) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := gitbinding.ValidateSource(source); err != nil {
		return err
	}
	return r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if registration, present, err := readOptionalRegistrationTx(tx, r.request.WorkspaceID); err != nil {
			return err
		} else if present {
			if err = wrecord.Refuse(tx, gitbinding.MatchSource(registration, source)); err != nil {
				return err
			}
		}
		if checkout, present, err := readOptionalCheckoutTx(tx, r.request.WorkspaceID); err != nil {
			return err
		} else if present && !gitbinding.EmbeddedMatches(source, checkout) {
			return tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		if _, err := tx.Put(gitbinding.SourceName, source); err != nil {
			return err
		}
		return tx.Verify(gitbinding.SourceName, source)
	})
}

// Source returns the exact committed source candidate after local structural
// validation and canonical-byte verification. It does not call Git.
func (r *Resource) Source(ctx context.Context) (gitrepocontract.Source, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (gitrepocontract.Source, error) {
		var source gitrepocontract.Source
		var readErr error
		source, readErr = readSourceTx(tx)
		if readErr != nil {
			return source, readErr
		}
		if registration, present, err := readOptionalRegistrationTx(tx, r.request.WorkspaceID); err != nil {
			return source, err
		} else if present {
			if err = wrecord.Refuse(tx, gitbinding.MatchSource(registration, source)); err != nil {
				return source, err
			}
		}
		checkout, present, err := readOptionalCheckoutTx(tx, r.request.WorkspaceID)
		if err != nil {
			return source, err
		}
		if present && !gitbinding.EmbeddedMatches(source, checkout) {
			return source, tx.Refuse(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
		}
		return source, nil
	})
}

// RecordCheckout commits the exact Git descriptor returned by provisioning.
// The embedded source is cross-checked against the canonical source record so
// it cannot become a second mutable source of truth.
func (r *Resource) RecordCheckout(ctx context.Context, checkout gitrepocontract.Checkout) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := gitbinding.ValidateCheckout(checkout); err != nil {
		return err
	}
	return r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		source, err := readRequiredSourceTx(tx)
		if err != nil {
			return err
		}
		if !gitbinding.EmbeddedMatches(source, checkout) {
			return tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		registration, present, err := readOptionalRegistrationTx(tx, r.request.WorkspaceID)
		if err != nil {
			return err
		}
		if present {
			if err = gitbinding.MatchCheckout(registration, checkout); err != nil {
				return tx.Refuse(err)
			}
		}
		if _, err = tx.Put(gitbinding.CheckoutName, checkout); err != nil {
			return err
		}
		return tx.Verify(gitbinding.CheckoutName, checkout)
	})
}

// Checkout returns the exact descriptor needed by the coordinator's
// already-authorized Git removal operation.
func (r *Resource) Checkout(ctx context.Context) (gitrepocontract.Checkout, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (gitrepocontract.Checkout, error) {
		var checkout gitrepocontract.Checkout
		var err error
		checkout, err = readCheckoutTx(tx, r.request.WorkspaceID)
		if err != nil {
			return checkout, err
		}
		source, err := readRequiredSourceTx(tx)
		if err != nil {
			return checkout, err
		}
		if !gitbinding.EmbeddedMatches(source, checkout) {
			return checkout, tx.Refuse(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
		}
		registration, present, err := readOptionalRegistrationTx(tx, r.request.WorkspaceID)
		if err != nil || !present {
			return checkout, err
		}
		return checkout, wrecord.Refuse(tx, gitbinding.MatchCheckout(registration, checkout))
	})
}

// RecordRegistration stores product-facing metadata while checking every
// overlapping field against the exact source and checkout descriptors when
// those records are present. Checkout remains the cleanup authority.
func (r *Resource) RecordRegistration(ctx context.Context, record registrationcontract.Registration) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := gitbinding.ValidateRegistration(record, r.request.WorkspaceID); err != nil {
		return err
	}
	return r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := validateRegistrationSourceTx(tx, record); err != nil {
			return err
		}
		if checkout, present, err := readOptionalCheckoutTx(tx, r.request.WorkspaceID); err != nil {
			return err
		} else if present {
			if err = gitbinding.MatchCheckout(record, checkout); err != nil {
				return err
			}
		}
		if _, err := tx.Put(gitbinding.RegistrationName, record); err != nil {
			return err
		}
		return tx.Verify(gitbinding.RegistrationName, record)
	})
}

func (r *Resource) Registration(ctx context.Context) (registrationcontract.Registration, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (registrationcontract.Registration, error) {
		var record registrationcontract.Registration
		var err error
		record, err = readRegistrationTx(tx, r.request.WorkspaceID)
		if err != nil {
			return record, err
		}
		if err = validateRegistrationSourceTx(tx, record); err != nil {
			return record, err
		}
		checkout, present, err := readOptionalCheckoutTx(tx, r.request.WorkspaceID)
		if err != nil {
			return record, err
		}
		if present {
			return record, wrecord.Refuse(tx, gitbinding.MatchCheckout(record, checkout))
		}
		return record, nil
	})
}

// readRequiredSourceTx reads source.json where the resource's records depend
// on it: its absence is an evidence fault.
func readRequiredSourceTx(tx *taskdir.ControlTransaction) (gitrepocontract.Source, error) {
	source, err := readSourceTx(tx)
	if err != nil {
		return gitrepocontract.Source{}, wrecord.Require(tx, err)
	}
	return source, nil
}

func readSourceTx(tx *taskdir.ControlTransaction) (gitrepocontract.Source, error) {
	var source gitrepocontract.Source
	if err := tx.Read(gitbinding.SourceName, &source); err != nil {
		return gitrepocontract.Source{}, wrecord.ClassifyRead(err)
	}
	if err := gitbinding.ValidateSource(source); err != nil {
		return gitrepocontract.Source{}, wrecord.Refuse(tx, err)
	}
	if err := tx.Verify(gitbinding.SourceName, source); err != nil {
		return gitrepocontract.Source{}, err
	}
	return source, nil
}

func readCheckoutTx(tx *taskdir.ControlTransaction, workspaceID string) (gitrepocontract.Checkout, error) {
	var checkout gitrepocontract.Checkout
	if err := tx.Read(gitbinding.CheckoutName, &checkout); err != nil {
		return gitrepocontract.Checkout{}, wrecord.ClassifyRead(err)
	}
	if err := gitbinding.ValidateCheckout(checkout); err != nil {
		return gitrepocontract.Checkout{}, wrecord.Refuse(tx, err)
	}
	if err := recordid.ValidateTaskID(workspaceID); err != nil {
		return gitrepocontract.Checkout{}, err
	}
	if err := tx.Verify(gitbinding.CheckoutName, checkout); err != nil {
		return gitrepocontract.Checkout{}, err
	}
	return checkout, nil
}

func readRegistrationTx(tx *taskdir.ControlTransaction, workspaceID string) (registrationcontract.Registration, error) {
	var record registrationcontract.Registration
	if err := tx.Read(gitbinding.RegistrationName, &record); err != nil {
		return registrationcontract.Registration{}, wrecord.ClassifyRead(err)
	}
	if err := gitbinding.ValidateRegistration(record, workspaceID); err != nil {
		return registrationcontract.Registration{}, wrecord.Refuse(tx, err)
	}
	if err := tx.Verify(gitbinding.RegistrationName, record); err != nil {
		return registrationcontract.Registration{}, err
	}
	return record, nil
}

func readOptionalCheckoutTx(tx *taskdir.ControlTransaction, workspaceID string) (gitrepocontract.Checkout, bool, error) {
	checkout, err := readCheckoutTx(tx, workspaceID)
	if task.RecordAbsent(err) {
		return gitrepocontract.Checkout{}, false, nil
	}
	if err != nil {
		return gitrepocontract.Checkout{}, false, err
	}
	return checkout, true, nil
}

func readOptionalRegistrationTx(tx *taskdir.ControlTransaction, workspaceID string) (registrationcontract.Registration, bool, error) {
	record, err := readRegistrationTx(tx, workspaceID)
	if task.RecordAbsent(err) {
		return registrationcontract.Registration{}, false, nil
	}
	if err != nil {
		return registrationcontract.Registration{}, false, err
	}
	return record, true, nil
}

// validateRegistrationSourceTx compares registration metadata with the
// authoritative source.json already stored in this transaction. It never
// derives a source record from the registration being validated.
func validateRegistrationSourceTx(tx *taskdir.ControlTransaction, record registrationcontract.Registration) error {
	source, err := readRequiredSourceTx(tx)
	if err != nil {
		return err
	}
	return wrecord.Refuse(tx, gitbinding.MatchSource(record, source))
}
