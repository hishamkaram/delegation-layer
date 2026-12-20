// Package predicate interprets sealed evidence without launch or storage authority.
package predicate

import (
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// ErrEvidenceAbsent means a declared optional artifact was absent at sealing.
// Undeclared names and missing/corrupt sealed files are evidence faults instead.
var ErrEvidenceAbsent = errors.New("declared optional evidence is absent")

// Recovery selection is deliberately separate from ordinary predicate
// resolution. A recovery target is an explicitly declared, current
// interpreter; it is never synthesized by changing the source predicate
// reference.
var (
	ErrRecoveryUnsupported = errors.New("predicate recovery is unsupported")
	ErrRecoveryAmbiguous   = errors.New("predicate recovery target is ambiguous")
)

type Stream uint8

const (
	Stdout Stream = iota + 1
	Stderr
)

type (
	// Input is transient interpretation context derived from the immutable
	// prepared request and sealed evidence; it is never persisted authority.
	// RequestedConfig is the task's requested configuration. Its Permission is
	// mandatory in every valid task, so an empty Permission means the caller
	// supplied no context. Empty Model and Effort are legitimate defaults.
	Input struct {
		Seal            exitrecord.ProviderExitRecord
		ExpectedSession tasksession.SessionExpectation
		RecordedSession *tasksession.SessionIdentity
		RequestedConfig taskrequest.TaskConfig
	}
	// Evidence supplies callback-scoped readers; retaining a reader does not retain access.
	Evidence interface {
		Read(Stream, func(io.Reader) error) error
	}
	// NamedEvidence extends streams without changing historical interpreter APIs.
	NamedEvidence interface {
		ReadNamed(string, func(io.Reader) error) error
	}
	Interpreter interface {
		Reference() predicateref.PredicateRef
		Evaluate(Input, Evidence, io.Writer) (taskinterpretation.Interpretation, error)
	}
	// RecoveryInterpreter is the narrow consumer-owned contract used by
	// offline rechecks. Reference identifies the registered interpreter;
	// Target identifies the explicit derived assessment predicate. Recover is
	// passed the original sealed input and must not rewrite its seal predicate.
	RecoveryInterpreter interface {
		Target() predicateref.PredicateRef
		Reference() predicateref.PredicateRef
		CanRecover(source predicateref.PredicateRef) bool
		Recover(Input, Evidence, io.Writer) (taskinterpretation.Interpretation, error)
	}
)
