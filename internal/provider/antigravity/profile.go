package antigravity

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	acpprotocol "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp"
	agyapproval "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/approval"
	agyargs "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/arguments"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	agyenv "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/environment"
	agyinventory "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/inventory"
	agypolicy "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/policy"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream"
	printidentity "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/identity"
	agyruntime "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/runtime"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// PrepareCandidate resolves only static task inputs and describes the
// supervised runtime capability probe. The core owns every provider process;
// the finalizer receives only the resulting nonsecret runtime facts.
// environment is the caller's selected launch environment.
func PrepareCandidate(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	candidate, err := prepareCandidate(request, environment, true, true)
	if err != nil {
		return candidate, err
	}
	return withPredicate(candidate, currentReference(request)), nil
}

// currentReference is the output contract of a new task: the task's own mode
// chooses between agy acp and print mode.
func currentReference(request taskspec.TaskRecord) predicateref.PredicateRef {
	if request.RequestedConfig.Interactive {
		return acpprotocol.Reference(request.Mode)
	}
	return printstream.NewRecordPrintInterpreter(request.Mode).Reference()
}

// validateInteractive requires the output contract to fit the launch, because
// each one can read only what its own launch prints.
func validateInteractive(request taskspec.TaskRecord, reference predicateref.PredicateRef) error {
	if request.RequestedConfig.Interactive != reference.Equal(acpprotocol.Reference(request.Mode)) {
		return fmt.Errorf("%w: Antigravity output contract does not match the interactive request", agycontract.ErrUnsupportedProfile)
	}
	return nil
}

// PrepareExistingCandidate retains the exact predicate selected at admission.
// The caller's environment resolves the executable, and it is the launch
// environment only where the record saved none.
func PrepareExistingCandidate(request taskspec.TaskRecord, meta taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	if err := validateInteractive(request, meta.Predicate); err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	candidate, err := prepareExistingCandidate(request, meta, environment)
	if err != nil {
		return candidate, err
	}
	return withRecordedPredicate(candidate, meta.Predicate), nil
}

// withRecordedPredicate retains a predicate the record selected and leaves the
// current one for a record that stored none.
func withRecordedPredicate(candidate providercandidate.ProfileCandidate, recorded predicateref.PredicateRef) providercandidate.ProfileCandidate {
	if recorded == (predicateref.PredicateRef{}) {
		return candidate
	}
	return withPredicate(candidate, recorded)
}

func withPredicate(candidate providercandidate.ProfileCandidate, reference predicateref.PredicateRef) providercandidate.ProfileCandidate {
	admit := candidate.Admit
	if admit != nil {
		candidate.Admit = func() (providerprofile.PreparedProfile, error) {
			prepared, err := admit()
			if err == nil {
				prepared.Plan.Predicate = reference
			}
			return prepared, err
		}
	}
	finalize := candidate.Finalize
	candidate.Finalize = func(data json.RawMessage, observed time.Time) (providerprofile.PreparedProfile, error) {
		prepared, err := finalize(data, observed)
		if err == nil {
			prepared.Plan.Predicate = reference
		}
		return prepared, err
	}
	return candidate
}

func prepareExistingCandidate(request taskspec.TaskRecord, meta taskmeta.MetaRecord, callerEnvironment []string) (providercandidate.ProfileCandidate, error) {
	if !providernative.HasNativeProfile(meta) {
		return prepareCandidate(request, callerEnvironment, false, false)
	}
	approval, err := agyapproval.Recorded(request.Mode, meta)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	var recordedRoots []string
	if meta.EffectiveConfig.Policy != nil {
		recordedRoots = meta.EffectiveConfig.Policy.WritableRoots
	}
	return prepareCandidateWithEnvironment(request, callerEnvironment, true, approval, meta.Environment, recordedRoots, meta.RuntimePreflightSHA256 != "")
}

// prepareSuccessorProfile keeps the native approval its predecessor was
// admitted under and its static-admission policy, and launches under the
// caller's current environment: the filtered values, derived roots, executable,
// and capability proof are those a new task admitted there would get.
func prepareSuccessorProfile(request taskspec.TaskRecord, predecessor taskmeta.MetaRecord, callerEnvironment []string) (providercandidate.ProfileCandidate, error) {
	approval, err := agyapproval.Recorded(request.Mode, predecessor)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	return prepareCandidateWithEnvironment(request, callerEnvironment, true, approval, nil, nil, predecessor.RuntimePreflightSHA256 != "")
}

func prepareCandidate(request taskspec.TaskRecord, callerEnvironment []string, native, allowStaticAdmit bool) (providercandidate.ProfileCandidate, error) {
	approval := agyapproval.Unattended
	if native {
		approval = agyapproval.ForMode(request.Mode)
	}
	return prepareCandidateWithEnvironment(request, callerEnvironment, native, approval, nil, nil, allowStaticAdmit)
}

// prepareCandidateWithEnvironment launches with recordedEnvironment when the
// task saved one, and otherwise with scope. The executable is always resolved
// through scope, the environment the caller prepares under.
func prepareCandidateWithEnvironment(request taskspec.TaskRecord, scope []string, native bool, approval string, recordedEnvironment, recordedRoots []string, allowStaticAdmit bool) (providercandidate.ProfileCandidate, error) {
	arguments, err := agyargs.ForCandidate(request, native, approval)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	prepareEnvironment := agyenv.Prepare
	if recordedEnvironment != nil || len(recordedRoots) > 0 {
		prepareEnvironment = agyenv.PrepareHistorical
	}
	environment, err := prepareEnvironment(agyenv.Select(scope, recordedEnvironment), native)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	environment.WritableRoots = agyenv.WritableRoots(environment.WritableRoots, recordedRoots)
	located, err := providercli.LocateCLI("agy", scope)
	if err != nil {
		return providercandidate.ProfileCandidate{}, prooferr.WithClass(agycontract.ErrUnsupportedProfile, err)
	}
	requirements := agyruntime.ForCandidate(request, native, approval)
	definition, err := providerinspection.NewRuntimeInspectionDefinition(located, request.CanonicalCwd, environment.Values, requirements)
	if err != nil {
		return providercandidate.ProfileCandidate{}, fmt.Errorf("%w: runtime inspection: %w", agycontract.ErrUnsupportedProfile, err)
	}
	capability, err := staticCapability(definition, native, allowStaticAdmit)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	inventory, err := candidateInventory(request, environment, native)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	candidate := providercandidate.ProfileCandidate{
		Directory:     request.CanonicalCwd,
		WritableRoots: slices.Clone(environment.WritableRoots),
		Inspection:    &definition,
		Finalize: func(data json.RawMessage, _ time.Time) (providerprofile.PreparedProfile, error) {
			facts, decodeErr := providerfacts.DecodeInspectionFacts(data)
			if decodeErr != nil || facts.Runtime == nil || facts.Native != nil {
				return providerprofile.PreparedProfile{}, fmt.Errorf("%w: invalid runtime inspection facts", agycontract.ErrUnsupportedProfile)
			}
			identity, finalErr := agyruntime.Decode(facts, located)
			if finalErr != nil {
				return providerprofile.PreparedProfile{}, finalErr
			}
			return buildPreparedCandidate(request, arguments, environment, identity, inventory, native, approval, printstream.NewCurrentPrintInterpreterForMode(request.Mode).Reference(), "")
		},
	}
	if capability != "" {
		candidate.Admit = func() (providerprofile.PreparedProfile, error) {
			identity := agyruntime.Identity{Executable: located.Path, SHA256: located.SHA256}
			return buildPreparedCandidate(request, arguments, environment, identity, inventory, true, approval, printstream.NewCurrentPrintInterpreterForMode(request.Mode).Reference(), capability)
		}
	}
	return candidate, nil
}

func staticCapability(definition providerinspection.InspectionDefinition, native, allowStaticAdmit bool) (string, error) {
	if !native || !allowStaticAdmit {
		return "", nil
	}
	return providerinspection.RuntimeCapabilityDigest(definition)
}

func buildPreparedCandidate(request taskspec.TaskRecord, arguments []string, environment agyenv.Profile, identity agyruntime.Identity, inventory agyinventory.PolicyInventory, native bool, approval string, predicateReference predicateref.PredicateRef, preflightSHA256 string) (providerprofile.PreparedProfile, error) {
	effective, err := candidateEffectiveConfig(request, environment, identity, inventory, native, approval)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	prepared := providerprofile.PreparedProfile{
		Plan:                   execution.Plan{Executable: identity.Executable, ExecutableSHA256: identity.SHA256, Arguments: slices.Clone(arguments), Directory: request.CanonicalCwd, Environment: slices.Clone(environment.Values), Predicate: predicateReference},
		ObservedVersion:        identity.Version,
		RuntimePreflightSHA256: preflightSHA256,
		Effective:              effective,
		WritableRoots:          slices.Clone(environment.WritableRoots),
	}
	// The ACP protocol is the sole stdout observer and records the exact
	// conversation itself, so its profile has no identity observer.
	if request.RequestedConfig.Interactive {
		prepared.Interaction = func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
			return acpprotocol.NewProtocol(request, expected, record)
		}
	} else {
		prepared.Identity = func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
			return printidentity.NewIdentityObserver(request.TaskID, expected, record)
		}
	}
	if err = prepared.ValidateAdmission(request); err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return prepared, nil
}

func candidateInventory(request taskspec.TaskRecord, environment agyenv.Profile, native bool) (agyinventory.PolicyInventory, error) {
	if native {
		return agyinventory.PolicyInventory{}, nil
	}
	return agyinventory.InventorySources(agyinventory.InventoryRequest{Home: environment.Home, Workspace: request.CanonicalCwd})
}

func candidateEffectiveConfig(request taskspec.TaskRecord, environment agyenv.Profile, identity agyruntime.Identity, inventory agyinventory.PolicyInventory, native bool, approval string) (effectivepolicy.EffectiveConfig, error) {
	if native {
		return providernative.NativeEffectiveConfig(request, environment.WritableRoots, identity.SHA256, approval)
	}
	return agypolicy.Resolve(identity, environment, inventory)
}
