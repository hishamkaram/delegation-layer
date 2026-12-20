package candidate

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// PrepareCandidate performs only static preparation. The app resolves any
// requested native inspection before finalizing and admitting an ordinary task.
type PrepareCandidate func(taskspec.TaskRecord, []string) (ProfileCandidate, error)

// PrepareExistingCandidate reconstructs a previously admitted profile when a
// provider has to retain a historical preparation contract across a release.
// New admission always uses PrepareCandidate.
type PrepareExistingCandidate func(taskspec.TaskRecord, taskmeta.MetaRecord, []string) (ProfileCandidate, error)

// ProfileCandidate separates a compiled policy description from its external
// inspection. Finalize is pure; it accepts only validated nonsecret facts.
// No process, storage, or supervisor authority crosses this boundary.
type ProfileCandidate struct {
	Directory     string
	WritableRoots []string
	Inspection    *providerinspection.InspectionDefinition
	// Admit prepares a static runtime-only contract. Its pending capability
	// digest requires this task's supervised preflight before execution.
	// Identity and interaction handlers must derive solely from the immutable
	// request and predicate, never from runtime observations.
	Admit    func() (providerprofile.PreparedProfile, error)
	Finalize func(facts json.RawMessage, now time.Time) (providerprofile.PreparedProfile, error)
	// AcceptRefreshedNativeFacts optionally decides whether a fresh native
	// projection that differs from the admission proof still supports the
	// launch this candidate records. Core calls it only for a mixed native and
	// runtime inspection, after both envelopes decode with runtime facts and
	// both projections are valid JSON objects; it receives their canonical
	// bytes. It is pure, returns nil or only NativeFactsRefusalError values,
	// and cannot relax anything else. Nil keeps exact canonical equality. An
	// accepted difference never rewrites the stored facts: Finalize receives
	// the fresh observation unchanged.
	AcceptRefreshedNativeFacts func(stored, fresh json.RawMessage) error
}

// AdmissionProfile is the single boundary for a runtime-only static profile.
// It binds the launched executable and required capability to this candidate
// without inventing inspected facts or an observed version.
func (c ProfileCandidate) AdmissionProfile(request taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
	if c.Admit == nil || c.Inspection == nil || !c.Inspection.RuntimeOnly() {
		return providerprofile.PreparedProfile{}, providercontract.ErrProfileUnavailable
	}
	profile, err := c.Admit()
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	capability, err := providerinspection.RuntimeCapabilityDigest(*c.Inspection)
	if err != nil || profile.RuntimePreflightSHA256 != capability || profile.Plan.Directory != c.Directory ||
		!slices.Equal(profile.WritableRoots, c.WritableRoots) {
		return providerprofile.PreparedProfile{}, taskfault.ErrIdentityMismatch
	}
	if err = c.ValidateRuntimeProfile(profile); err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	profile.Plan.RuntimePreflightSHA256 = capability
	if err = profile.ValidateAdmission(request); err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return providerprofile.Clone(profile), nil
}

// ValidateRuntimeProfile binds the execution plan to the executable whose
// runtime-only capabilities are inspected. Native projections retain their
// separate helper identity and are not subject to this equality.
func (c ProfileCandidate) ValidateRuntimeProfile(profile providerprofile.PreparedProfile) error {
	if c.Inspection == nil || !c.Inspection.RuntimeOnly() {
		return nil
	}
	if profile.Plan.Executable != c.Inspection.Runtime.Executable || profile.Plan.ExecutableSHA256 != c.Inspection.Runtime.ExecutableSHA256 {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// ValidateStatePlacement reuses the admitted-profile overlap rules before an
// inspection exists. Static validation cannot depend on native credential data.
func (c ProfileCandidate) ValidateStatePlacement(root string) error {
	return (providerprofile.PreparedProfile{
		Plan:          execution.Plan{Directory: c.Directory},
		WritableRoots: c.WritableRoots,
	}).ValidateStatePlacement(root)
}

// ReadyCandidate adapts an existing finite profile factory to the two-stage
// contract. It cannot consume inspection facts or acquire process authority.
// The factory owns its complete hermetic launch environment; the supplied
// caller environment is deliberately unused. Environment-aware factories use
// PrepareCandidate directly.
func ReadyCandidate(prepare providerprofile.PrepareProfile) PrepareCandidate {
	return func(request taskspec.TaskRecord, _ []string) (ProfileCandidate, error) {
		if prepare == nil {
			return ProfileCandidate{}, providercontract.ErrProfileUnavailable
		}
		profile, err := prepare(request)
		if err != nil {
			return ProfileCandidate{}, err
		}
		if err = profile.Validate(request); err != nil {
			return ProfileCandidate{}, err
		}
		profile = providerprofile.Clone(profile)
		return ProfileCandidate{
			Directory:     profile.Plan.Directory,
			WritableRoots: slices.Clone(profile.WritableRoots),
			Finalize: func(facts json.RawMessage, _ time.Time) (providerprofile.PreparedProfile, error) {
				if len(facts) != 0 {
					return providerprofile.PreparedProfile{}, fmt.Errorf("%w: ready profile received unexpected inspection facts", providercontract.ErrProfileUnavailable)
				}
				return providerprofile.Clone(profile), nil
			},
		}, nil
	}
}
