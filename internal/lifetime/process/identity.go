package process

import (
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
)

// ProcessRef is the immutable identity of the lifetime worker. It fences
// recovery from publishing scope termination while a worker that received a
// launch acknowledgement can still start native work.
type ProcessRef struct {
	pid        int
	startToken string
}

func NewProcessRef(pid int, startToken string) (ProcessRef, error) {
	ref := ProcessRef{pid: pid, startToken: startToken}
	if err := incarnation.Validate(ref.pid, ref.startToken); err != nil {
		return ProcessRef{}, err
	}
	return ref, nil
}

func (r ProcessRef) PID() int           { return r.pid }
func (r ProcessRef) StartToken() string { return r.startToken }

// SameProcess compares two recorded identities using native incarnation semantics.
// It observes no process and therefore makes no liveness or ownership claim.
func SameProcess(observed, persisted ProcessRef) (bool, error) {
	if err := incarnation.Validate(observed.pid, observed.startToken); err != nil {
		return false, err
	}
	if err := incarnation.Validate(persisted.pid, persisted.startToken); err != nil {
		return false, err
	}
	return observed.pid == persisted.pid && incarnation.Matches(observed.startToken, persisted.startToken), nil
}
