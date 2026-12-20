package setup

import (
	"errors"
	"fmt"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

var ErrInvalid = errors.New("task lifetime guardian: invalid configuration")

func validateLifetimeGuardianOptions(options Options) error {
	validators := [...]func(Options) error{
		validateLifetimeGuardianIdentity,
		validateLifetimeGuardianProofs,
		validateLifetimeGuardianRuntime,
		validateLifetimeGuardianTiming,
	}
	for _, validate := range validators {
		if err := validate(options); err != nil {
			return err
		}
	}
	return nil
}

func validateLifetimeGuardianIdentity(options Options) error {
	if recordid.ValidateRootID(options.RootID) != nil || recordid.ValidateTaskID(options.TaskID) != nil {
		return fmt.Errorf("%w: root and task IDs are required", ErrInvalid)
	}
	if options.OwnerKind != lifetimerecord.LifetimeOwnerTask && options.OwnerKind != lifetimerecord.LifetimeOwnerInspection && options.OwnerKind != lifetimerecord.LifetimeOwnerWorkspace {
		return fmt.Errorf("%w: lifetime owner kind is invalid", ErrInvalid)
	}
	return nil
}

func validateLifetimeGuardianProofs(options Options) error {
	if options.OwnerKind != lifetimerecord.LifetimeOwnerTask && options.UserStop != nil {
		return fmt.Errorf("%w: user stop polling requires a task owner", ErrInvalid)
	}
	return nil
}

func validateLifetimeGuardianRuntime(options Options) error {
	if options.Deadline.IsZero() != options.Unlimited || options.Unlimited && options.OwnerKind != lifetimerecord.LifetimeOwnerTask {
		return fmt.Errorf("%w: deadline is required", ErrInvalid)
	}
	if options.Records == nil || options.AcquireOwner == nil || options.ReconcileOwned == nil || options.Worker == nil || options.Connection == nil {
		return fmt.Errorf("%w: owner, records, worker, and control connection are required", ErrInvalid)
	}
	return nil
}

func validateLifetimeGuardianTiming(options Options) error {
	if options.CleanupTimeout < 0 {
		return fmt.Errorf("%w: cleanup timeout must be positive", ErrInvalid)
	}
	if options.StopPoll < 0 || (options.UserStop != nil && options.StopPoll == 0) || (options.UserStop == nil && options.StopPoll != 0) {
		return fmt.Errorf("%w: user stop polling is invalid", ErrInvalid)
	}
	return nil
}
