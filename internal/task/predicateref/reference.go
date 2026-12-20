package predicateref

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
)

// PredicateRef identifies a pure publication predicate contract.
type PredicateRef struct {
	Adapter string `json:"adapter"`
	Mode    string `json:"mode"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

// Equal returns true if two PredicateRefs are identical in all fields.
func (p PredicateRef) Equal(other PredicateRef) bool {
	return p.Adapter == other.Adapter &&
		p.Mode == other.Mode &&
		p.Version == other.Version &&
		p.SHA256 == other.SHA256
}

// ValidatePredicateRef checks record shape, without requiring the implementation
// to remain installed. Recovery performs a separate exact registry lookup.
func ValidatePredicateRef(ref PredicateRef) error {
	if err := policy.ValidateProvider(ref.Adapter); err != nil {
		return err
	}
	if ref.Mode == "" {
		return errors.New("missing predicate mode")
	}
	if err := policy.ValidateMode(ref.Mode); err != nil {
		return err
	}
	if !recordtext.Nonblank(ref.Version) {
		return errors.New("missing predicate version")
	}
	return taskdigest.ValidateSHA256(ref.SHA256)
}

// fixturePredicateV1Contract is the checked-in immutable interpretation contract.
// Its exact bytes define the digest. Changing any rule requires a new version
// and retaining this implementation when recovery of v1 remains supported.
const fixturePredicateV1Contract = `{"adapter":"fixture:test","mode":"read-only","version":"1","raw":["raw/stderr","raw/stdout"],"success":"started,exit_code=0,error=empty,stdout-size>0; preserve every stdout byte","refusals":{"start_failed":"start_failed: <error>","error":"capture_error: <error>","nonzero_exit":"provider_exit: <decimal-exit-code>","empty_stdout":"empty_answer"},"precedence":["start_failed","error","nonzero_exit","empty_stdout","success"]}` + "\n"

// FixturePredicateRef returns the explicitly registered fixture predicate.
// Native provider predicates are registered by their provider adapters.
func FixturePredicateRef() PredicateRef {
	return PredicateRef{
		Adapter: "fixture:test",
		Mode:    "read-only",
		Version: "1",
		SHA256:  taskdigest.ComputeSHA256([]byte(fixturePredicateV1Contract)),
	}
}
