package provider

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerdescriptor "github.com/hishamkaram/delegation-layer/internal/provider/descriptor"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Catalog is an immutable snapshot of the explicit registrations supplied by
// a composition root. The maps and slices are private so callers cannot alter
// registration or interpreter selection after construction.
type Catalog struct {
	entries     []Registration
	byID        map[string]int
	registry    predicate.Registry
	initialized bool
}

// NewCatalog validates and snapshots one production registration list. IDs and
// exact predicate references are unique across the complete list, including
// historical-only entries.
func NewCatalog(registrations ...Registration) (Catalog, error) {
	entries := make([]Registration, 0, len(registrations))
	byID := make(map[string]int, len(registrations))
	allInterpreters := make([]predicate.Interpreter, 0)
	seenRefs := make(map[string]struct{})

	for _, supplied := range registrations {
		registration, err := normalizeRegistration(supplied)
		if err != nil {
			return Catalog{}, err
		}
		if _, exists := byID[registration.Description.ID]; exists {
			return Catalog{}, fmt.Errorf("%w: %s", ErrDuplicateProvider, registration.Description.ID)
		}
		interpreters, err := validateInterpreters(registration, seenRefs)
		if err != nil {
			return Catalog{}, err
		}
		allInterpreters = append(allInterpreters, interpreters...)
		byID[registration.Description.ID] = len(entries)
		entries = append(entries, registration)
	}

	slices.SortFunc(entries, func(left, right Registration) int {
		return strings.Compare(left.Description.ID, right.Description.ID)
	})
	byID = make(map[string]int, len(entries))
	for index := range entries {
		byID[entries[index].Description.ID] = index
	}
	registry, err := predicate.New(allInterpreters...)
	if err != nil {
		return Catalog{}, fmt.Errorf("building provider predicate registry: %w", err)
	}
	return Catalog{entries: entries, byID: byID, registry: registry, initialized: true}, nil
}

func normalizeRegistration(supplied Registration) (Registration, error) {
	registration := supplied
	if registration.Description.Continuation == "" {
		// Empty is the historical zero value for registrations created before
		// continuation metadata was added. Preserve the legacy capability when
		// the registration already advertised continuation support.
		if slices.Contains(registration.Description.SupportedOptions, providercontract.OptionContinuation) {
			registration.Description.Continuation = providercontract.ContinuationNative
		} else {
			registration.Description.Continuation = providercontract.ContinuationUnsupported
		}
	}
	if err := providerdescriptor.Validate(registration.Description); err != nil {
		return Registration{}, err
	}
	if registration.Description.Discoverable && registration.Prepare == nil {
		return Registration{}, fmt.Errorf("%w: discoverable provider %s has no preparation", providerdescriptor.ErrInvalidDescriptor, registration.Description.ID)
	}
	if registration.Prepare != nil && !registration.Description.Discoverable {
		return Registration{}, fmt.Errorf("%w: launchable provider %s must be discoverable", providerdescriptor.ErrInvalidDescriptor, registration.Description.ID)
	}
	if registration.Prepare != nil && len(registration.Interpreters) == 0 {
		return Registration{}, fmt.Errorf("%w: provider %s has no interpreter", providerdescriptor.ErrInvalidDescriptor, registration.Description.ID)
	}
	registration.Description.RequiredOptions = slices.Clone(registration.Description.RequiredOptions)
	slices.Sort(registration.Description.RequiredOptions)
	registration.Description.SupportedOptions = slices.Clone(registration.Description.SupportedOptions)
	slices.Sort(registration.Description.SupportedOptions)
	registration.Description.Interaction.SupportedModes = slices.Clone(registration.Description.Interaction.SupportedModes)
	registration.Description.SupportedModes = slices.Clone(registration.Description.SupportedModes)
	slices.Sort(registration.Description.SupportedModes)
	registration.Description.Runtime.VersionArgs = slices.Clone(registration.Description.Runtime.VersionArgs)
	registration.Description.Runtime.HelpArgs = slices.Clone(registration.Description.Runtime.HelpArgs)
	registration.Description.Runtime.RequiredFlags = slices.Clone(registration.Description.Runtime.RequiredFlags)
	slices.Sort(registration.Description.Runtime.RequiredFlags)
	registration.Interpreters = slices.Clone(registration.Interpreters)
	return registration, nil
}

func validateInterpreters(registration Registration, seenRefs map[string]struct{}) ([]predicate.Interpreter, error) {
	for _, interpreter := range registration.Interpreters {
		if isNilInterpreter(interpreter) {
			return nil, fmt.Errorf("%w: provider %s has a nil interpreter", providerdescriptor.ErrInvalidDescriptor, registration.Description.ID)
		}
		ref := interpreter.Reference()
		if err := predicateref.ValidatePredicateRef(ref); err != nil {
			return nil, fmt.Errorf("%w: provider %s predicate: %w", providerdescriptor.ErrInvalidDescriptor, registration.Description.ID, err)
		}
		if ref.Adapter != registration.Description.ID {
			return nil, fmt.Errorf("%w: predicate adapter does not match %s", providerdescriptor.ErrInvalidDescriptor, registration.Description.ID)
		}
		key := predicateKey(ref)
		if _, exists := seenRefs[key]; exists {
			return nil, fmt.Errorf("%w: %s/%s/%s", ErrDuplicatePredicate, ref.Adapter, ref.Mode, ref.Version)
		}
		seenRefs[key] = struct{}{}
	}
	return registration.Interpreters, nil
}

func predicateKey(ref predicateref.PredicateRef) string {
	return strings.Join([]string{ref.Adapter, ref.Mode, ref.Version, ref.SHA256}, "\x00")
}

func isNilInterpreter(interpreter predicate.Interpreter) bool {
	value := reflect.ValueOf(interpreter)
	if !value.IsValid() {
		return true
	}
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	case reflect.Invalid, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr, reflect.Float32, reflect.Float64,
		reflect.Complex64, reflect.Complex128, reflect.Array, reflect.String, reflect.Struct, reflect.UnsafePointer:
		return false
	}
	panic("unreachable reflect.Kind")
}

// IsZero reports whether c has not been constructed by NewCatalog.
func (c Catalog) IsZero() bool { return !c.initialized }

// Lookup returns a defensive copy of one registration by its structural ID.
func (c Catalog) Lookup(id string) (Registration, error) {
	if err := config.ValidateProvider(id); err != nil {
		return Registration{}, err
	}
	index, ok := c.byID[id]
	if !ok {
		return Registration{}, prooferr.WithClass(providercontract.ErrProfileUnavailable, fmt.Errorf("%w: %s", config.ErrUnsupportedProvider, id))
	}
	return cloneRegistration(c.entries[index]), nil
}

func cloneRegistration(registration Registration) Registration {
	registration.Description.RequiredOptions = slices.Clone(registration.Description.RequiredOptions)
	slices.Sort(registration.Description.RequiredOptions)
	registration.Description.SupportedOptions = slices.Clone(registration.Description.SupportedOptions)
	registration.Description.Interaction.SupportedModes = slices.Clone(registration.Description.Interaction.SupportedModes)
	registration.Description.SupportedModes = slices.Clone(registration.Description.SupportedModes)
	registration.Description.Runtime.VersionArgs = slices.Clone(registration.Description.Runtime.VersionArgs)
	registration.Description.Runtime.HelpArgs = slices.Clone(registration.Description.Runtime.HelpArgs)
	registration.Description.Runtime.RequiredFlags = slices.Clone(registration.Description.Runtime.RequiredFlags)
	registration.Interpreters = slices.Clone(registration.Interpreters)
	return registration
}

// DefaultInteractive reports whether a new task for the provider is interactive
// when its caller chose no mode. An unknown provider has no default; admission
// reports it.
func (c Catalog) DefaultInteractive(id string) bool {
	registration, err := c.Lookup(id)
	return err == nil && registration.Description.DefaultInteractive
}

// Display returns the converter for a saved task's output. A provider without
// one, or one this release does not know, can still be watched as native output.
func (c Catalog) Display(request taskspec.TaskRecord) (display.Converter, bool) {
	registration, err := c.Lookup(request.Provider)
	if err != nil || registration.Display == nil {
		return display.Converter{}, false
	}
	return registration.Display(request), true
}

// Descriptions returns discoverable metadata in deterministic provider-ID
// order. No executable, policy, authentication, supervisor, or filesystem
// probe occurs while producing this snapshot.
func (c Catalog) Descriptions() []providercontract.Description {
	if c.IsZero() {
		return nil
	}
	result := make([]providercontract.Description, 0, len(c.entries))
	for _, registration := range c.entries {
		if registration.Description.Discoverable {
			result = append(result, cloneRegistration(registration).Description)
		}
	}
	return result
}

// Registry returns the immutable predicate registry, including historical
// registrations that are intentionally omitted from discovery.
func (c Catalog) Registry() predicate.Registry { return c.registry }

// ValidateContinuation checks shared identity and any adapter-specific
// exact-session constraints before lifecycle recovery can release a
// predecessor session. The prepared predecessor record supplies the sealed
// adapter contract that governed its original launch.
func (c Catalog) ValidateContinuation(predecessor taskspec.TaskRecord, predecessorMeta taskmeta.MetaRecord, successor taskspec.TaskRecord) error {
	if predecessor.Provider != successor.Provider || predecessor.Mode != successor.Mode {
		return taskspec.PredecessorConflict(taskfault.ErrIdentityMismatch)
	}
	registration, err := c.Lookup(successor.Provider)
	if err != nil {
		return err
	}
	if registration.ValidateContinuation == nil {
		return nil
	}
	return taskspec.PredecessorConflict(registration.ValidateContinuation(predecessor, predecessorMeta, successor))
}

// ValidateRequest checks provider capabilities before any preparation or
// supervisor admission. Structural task validation remains in config/task.
func (c Catalog) ValidateRequest(request taskspec.TaskRecord) error {
	if err := config.ValidateProvider(request.Provider); err != nil {
		return err
	}
	registration, err := c.Lookup(request.Provider)
	if err != nil {
		return err
	}
	if registration.Prepare == nil {
		return fmt.Errorf("%w: %s has no launch profile", providercontract.ErrProfileUnavailable, request.Provider)
	}
	return providerpermission.Validate(request, registration.Description)
}

// Candidate validates capabilities and obtains static preparation inputs. Its
// finalizer retains artifact and effective-profile checks after inspection.
func (c Catalog) Candidate(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	return c.candidate(request, environment, func(registration Registration, environment []string) (providercandidate.ProfileCandidate, error) {
		return registration.Prepare(request, environment)
	})
}

// ExistingCandidate reconstructs a profile for an already admitted task. A
// provider may use this boundary to retain a historical preparation contract;
// new admission remains on Candidate or SuccessorCandidate.
func (c Catalog) ExistingCandidate(request taskspec.TaskRecord, meta taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	return c.candidate(request, environment, func(registration Registration, environment []string) (providercandidate.ProfileCandidate, error) {
		return prepareRecorded(registration, request, meta, environment)
	})
}

// SuccessorCandidate prepares a new exact-session continuation task. The
// predecessor's immutable record decides only compatibility and eligibility;
// the environment argument is the successor's own launch scope, from which a
// production PrepareSuccessor hook takes the filtered launch values, writable
// roots, and capability inspection. The hook may also select the current
// compatible output interpreter for the new task. A registration without the
// hook, such as a custom or historical one, is prepared as by ExistingCandidate
// and keeps that path's recorded environment rules. The predecessor record is
// never modified.
func (c Catalog) SuccessorCandidate(request taskspec.TaskRecord, predecessorMeta taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	return c.candidate(request, environment, func(registration Registration, environment []string) (providercandidate.ProfileCandidate, error) {
		if registration.PrepareSuccessor != nil {
			return registration.PrepareSuccessor(request, predecessorMeta, environment)
		}
		return prepareRecorded(registration, request, predecessorMeta, environment)
	})
}

// prepareRecorded reconstructs the recorded preparation contract: the
// provider's PrepareExisting hook, or its current Prepare when it has none.
func prepareRecorded(registration Registration, request taskspec.TaskRecord, meta taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	if registration.PrepareExisting != nil {
		return registration.PrepareExisting(request, meta, environment)
	}
	return registration.Prepare(request, environment)
}

// candidatePreparer selects the provider preparation operation for one
// registration. Every operation shares the validation and binding below.
type candidatePreparer func(Registration, []string) (providercandidate.ProfileCandidate, error)

// candidate requires the caller's captured launch environment. Nil means the
// composition never captured one; it fails instead of reading the process
// environment. A nonnil empty environment is an explicit selection. The
// provider receives an independent copy, so its preparation cannot change the
// caller's snapshot.
func (c Catalog) candidate(request taskspec.TaskRecord, environment []string, prepare candidatePreparer) (providercandidate.ProfileCandidate, error) {
	if environment == nil {
		return providercandidate.ProfileCandidate{}, fmt.Errorf("%w: provider preparation environment was not captured", task.ErrEvidenceFault)
	}
	if err := c.ValidateRequest(request); err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	registration, err := c.Lookup(request.Provider)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	candidate, err := prepare(registration, slices.Clone(environment))
	if err != nil {
		return providercandidate.ProfileCandidate{}, prooferr.WithClass(providercontract.ErrProfileUnavailable, err)
	}
	return providercandidate.Bind(request, candidate, c.registry)
}

// Prepare preserves the finite preparation path for providers without native
// inspection. It cannot bypass an inspection-dependent candidate's proof.
func (c Catalog) Prepare(request taskspec.TaskRecord, environment []string) (providerprofile.PreparedProfile, error) {
	candidate, err := c.Candidate(request, environment)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	if candidate.Inspection != nil {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: native inspection is required", providercontract.ErrProfileUnavailable)
	}
	return candidate.Finalize(nil, time.Now())
}
