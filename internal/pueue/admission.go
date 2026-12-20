package pueue

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfacts"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// CheckPrivateAdmissionRuntime observes the canonical readiness predicate
// under the shared generation lease. Only a known mismatch refuses early;
// incomplete facts remain for the existing owners and final SubmissionGate.
// This observation neither mutates state nor grants continuing admission.
func CheckPrivateAdmissionRuntime(ctx context.Context, root string, runtime supervisorref.SupervisorRef) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !supervisorroot.IsPrivateConfig(root, runtime.ConfigPath) {
		return protocol.ErrConfiguration
	}
	if err := generationref.Validate(runtime); err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return WithSupervisorLeaseContext(ctx, root, func(locked context.Context) error {
		facts, err := generationfacts.Load(root)
		if err != nil {
			return errors.Join(err, locked.Err())
		}
		refused, err := facts.RuntimeRefused(runtime)
		if err != nil {
			return errors.Join(err, locked.Err())
		}
		if err = locked.Err(); err != nil {
			return err
		}
		if refused {
			return ErrPrivateSupervisorSubmissionIncomplete
		}
		return nil
	})
}

// SubmissionAuthorization carries application-owned generation evidence into
// the infrastructure operation that consumes it. A nil staged capability means
// the application has no durable staged-launch evidence, so staged callers must
// probe the command surface before consuming a create-once permit.
type SubmissionAuthorization struct {
	StagedLaunchCapability *StagedLaunchCapability
}

// SubmissionGate lets the application validate its own generation evidence
// while the private supervisor's shared generation lease is still held.
//
// A nil gate is legal and means no application admission check: only the
// private Drain fence and runtime-binding check run, and a staged entry
// observes the staged launch capability itself. Production admission passes
// the application's gate; nil is for callers with no application authority
// to consult, such as transport tests.
type SubmissionGate func(context.Context, supervisorref.SupervisorRef) (SubmissionAuthorization, error)

func (c *Client) checkSubmissionGate(ctx context.Context, gate SubmissionGate) (SubmissionAuthorization, error) {
	// The logical binding owns the generation lease and its Drain fence.
	// A recovery alias or migration config is transport, never another owner.
	if root, private := supervisorroot.ForConfig(c.binding.ConfigPath); private {
		record, _, err := bootstraprecord.Read(root)
		if err != nil {
			return SubmissionAuthorization{}, err
		}
		if record.DrainV1 != nil {
			return SubmissionAuthorization{}, upgradestate.ErrPrivateUpgradePending
		}
		if c.runtimeBinding.ConfigPath != c.binding.ConfigPath {
			return SubmissionAuthorization{}, ErrPrivateSupervisorSubmissionIncomplete
		}
	}
	if gate == nil {
		return SubmissionAuthorization{}, nil
	}
	return gate(ctx, c.runtimeBinding)
}

// AcknowledgePrivateSubmissionAuthority proves the generation, restart and
// scheduling records a submission gate has just accepted. The gate calls it
// once, after its last read and under the generation lease it still holds,
// before it returns authorization: a record whose writer stopped before its
// barrier must not admit work that a crash would then strand. A refusing gate
// and every report reader never call it.
func AcknowledgePrivateSubmissionAuthority(stateRoot string) error {
	if !supervisorroot.IsPrivateConfig(stateRoot, supervisorroot.ConfigPath(stateRoot)) {
		return protocol.ErrConfiguration
	}
	return recordfile.Acknowledge(filepath.Join(stateRoot, privatepath.SupervisorDirectory))
}
