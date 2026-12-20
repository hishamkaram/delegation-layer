package resolvers

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

var ErrResolver = errors.New("resolver failed")

type Func func(ctx context.Context) (resourceadmission.Target, error)

func (f Func) ResolveTarget(ctx context.Context) (resourceadmission.Target, error) {
	return f(ctx)
}

// Sequence returns the scripted targets in order; the last repeats.
type Sequence struct {
	targets []resourceadmission.Target
	errs    []error
	calls   int
}

func (s *Sequence) ResolveTarget(context.Context) (resourceadmission.Target, error) {
	i := min(s.calls, len(s.targets)-1)
	s.calls++
	var err error
	if i < len(s.errs) {
		err = s.errs[i]
	}
	return s.targets[i], err
}

func Target() resourceadmission.Target {
	return resourceadmission.Target{Identity: "daemon-1:start-7", PID: 4242}
}

func Steady() *Sequence {
	return New([]resourceadmission.Target{Target()}, nil)
}

func New(targets []resourceadmission.Target, errs []error) *Sequence {
	return &Sequence{targets: targets, errs: errs}
}

func (s *Sequence) Calls() int { return s.calls }
