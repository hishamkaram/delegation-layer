package provider

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

var (
	// ErrDuplicateProvider identifies a catalog containing two registrations for
	// the same provider identifier.
	ErrDuplicateProvider = errors.New("duplicate provider registration")
	// ErrDuplicatePredicate identifies a catalog containing one exact predicate
	// reference more than once.
	ErrDuplicatePredicate = errors.New("duplicate provider predicate reference")
)

// Registration is one explicit catalog entry. A nil Prepare function is
// valid for historical-only predicate registrations and never grants launch
// authority. PrepareSuccessor is an optional PrepareExisting-shaped hook for a
// new exact-session continuation task. It receives the predecessor's immutable
// record for compatibility and eligibility only, derives launch values from
// the environment argument, which is the successor's own scope, and may select
// the current compatible output interpreter, which PrepareExisting must not.
// Every production continuation adapter declares it; without it, as for a
// custom or historical registration, the catalog falls back to PrepareExisting,
// then Prepare.
type Registration struct {
	// Models describes optional advisory discovery. It grants no task admission.
	Models               func() providermodels.ModelDiscoveryDefinition
	Description          contract.Description
	Prepare              providercandidate.PrepareCandidate
	PrepareExisting      providercandidate.PrepareExistingCandidate
	PrepareSuccessor     providercandidate.PrepareExistingCandidate
	ValidateContinuation ContinuationValidator
	Interpreters         []predicate.Interpreter
	// Display picks the converter for the output of one saved request. It is
	// optional, serves only people who watch a task, and decides no result.
	Display func(taskspec.TaskRecord) display.Converter
}

// ContinuationValidator checks provider-owned compatibility between a
// predecessor request and its proposed successor. predecessorMeta is the
// predecessor's immutable prepared record, including the sealed predicate
// version that can affect provider continuation semantics. The catalog
// performs the shared provider and permission identity checks before invoking
// it.
type ContinuationValidator func(predecessor taskspec.TaskRecord, predecessorMeta taskmeta.MetaRecord, successor taskspec.TaskRecord) error
