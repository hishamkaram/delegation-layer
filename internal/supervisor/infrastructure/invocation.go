package infrastructure

import (
	"context"
	"fmt"
	"os"

	processplacement "github.com/hishamkaram/delegation-layer/internal/lifetime/placement"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// InvocationSource owns an immutable observation of the actual command entry.
// Capture it before opening the target or applying selected launch environments.
// Its zero value is invalid. An origin locator supplies routing data only;
// outside capture requires a separate native containment check.
type InvocationSource struct {
	origin  infraorigin.Origin
	outside capturedProducerStarter
}

func CaptureInvocationSource(ctx context.Context) (InvocationSource, error) {
	if ctx == nil {
		return InvocationSource{}, os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return InvocationSource{}, err
	}
	environment := os.Environ()
	origin, found, err := infraorigin.ReadOrigin(environment)
	if err != nil {
		// Codec errors may quote environment content; expose only the safe category.
		return InvocationSource{}, fmt.Errorf("%w: invalid invocation origin", infraorigin.ErrIdentity)
	}
	if found {
		return InvocationSource{origin: origin}, nil
	}
	outside, err := captureOutsideProducer(ctx, environment)
	if err != nil {
		return InvocationSource{}, err
	}
	return InvocationSource{outside: outside}, nil
}

// Origin returns the original invocation's locator, never native authority.
func (s InvocationSource) Origin() (infraorigin.Origin, bool) {
	return s.origin, s.origin.Root() != ""
}

// EstablishOutside uses only this invocation's captured outside environment.
// Any nonnil attempt transfers cleanup ownership, including on error; the
// caller retains the borrowed target Store until the attempt is closed.
func (s InvocationSource) EstablishOutside(ctx context.Context, target *taskdir.Store, request EstablishmentRequest, host EstablishmentHost) (*StartupAttempt, error) {
	return s.establishOutside(ctx, target, request, host, producerNative{})
}

func (s InvocationSource) establishOutside(ctx context.Context, target *taskdir.Store, request EstablishmentRequest, host EstablishmentHost, native producerNative) (*StartupAttempt, error) {
	if ctx == nil || target == nil || host == nil {
		return nil, os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.origin.Root() != "" {
		return nil, fmt.Errorf("%w: invocation origin requires owner routing", infraorigin.ErrIdentity)
	}
	if s.outside.environment == nil {
		return nil, os.ErrInvalid
	}
	return establishCaptured(ctx, target, request, capturedEstablishment{starter: s.outside, prepare: host.PrepareOutsideRunner}, native)
}

// EstablishmentHost supplies artifacts through fixed trusted app composition.
// It is separate from the resident EntryHost. The caller must classify outside
// placement from the original captured/native observations before invoking it,
// and retain the target pin and instance boundary. This port grants no placement
// or daemon Start authority and accepts no executable paths from a request.
type EstablishmentHost interface {
	PrepareOutsideRunner(context.Context, *taskdir.Store) (string, error)
}

// Captured before target work, with no source-root resource guard retained.
// Only trusted outside entry or an authenticated resident can construct it.
// A nonnil environment distinguishes successful capture, including empty input.
type capturedProducerStarter struct {
	environment []string
	kind        infrastartup.ProducerKind
}

type capturedEstablishment struct {
	starter capturedProducerStarter
	prepare func(context.Context, *taskdir.Store) (string, error)
}

func captureOutsideProducer(ctx context.Context, environment []string) (capturedProducerStarter, error) {
	if err := processplacement.CheckCurrentTaskContainment(ctx, environment); err != nil {
		return capturedProducerStarter{}, err
	}
	return capturedProducerStarter{
		environment: append([]string{}, environment...),
		kind:        infrastartup.ProducerOutside,
	}, nil
}

// Authentication is rechecked on the actual resident, and every source guard
// is dropped before B is opened.
// Accepted server work must stay registered until its target work has finished.
func (e *ownedResidentEntry) captureOwnerProducer(ctx context.Context) (capturedProducerStarter, error) {
	if e == nil || ctx == nil {
		return capturedProducerStarter{}, os.ErrInvalid
	}
	environment := os.Environ()
	if err := processplacement.CheckCurrentTaskContainment(ctx, environment); err != nil {
		return capturedProducerStarter{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.grant == nil || e.grant.entry != e || e.journal == nil || e.lease == nil {
		return capturedProducerStarter{}, os.ErrClosed
	}
	if err := e.validateResident(ctx); err != nil {
		return capturedProducerStarter{}, err
	}
	return capturedProducerStarter{
		environment: append([]string{}, environment...),
		kind:        infrastartup.ProducerResident,
	}, nil
}
