package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ErrForwardedStateUnreadable marks a relayed establishment that stopped
// because the helper could not read the target root or its staged launch
// context.
var ErrForwardedStateUnreadable = errors.New("forwarded establishment state is unreadable")

// ForwardedEstablishment is an outside caller's establishment request relayed
// to a helper process, such as the macOS GUI login session helper. Context
// names the launch context the caller already staged in the target root.
type ForwardedEstablishment struct {
	Context     LaunchContextReference
	Initial     InitialOperation
	Deadline    time.Time
	Environment []string
}

// ForwardableEnvironment returns a copy of this outside invocation's captured
// environment for a relayed establishment. Nested invocations have none.
func (s InvocationSource) ForwardableEnvironment() ([]string, bool) {
	if s.origin.root != "" || s.outside.environment == nil || s.outside.kind != producerOutside {
		return nil, false
	}
	return slices.Clone(s.outside.environment), true
}

// EstablishForwardedOutside runs a relayed outside establishment in the current
// process. The helper must itself be outside every task; it applies the
// caller's environment through the same containment check, acceptance,
// election and native child owner as EstablishOutside. The launch context comes
// only from the target's staged record, never from the relay.
func EstablishForwardedOutside(ctx context.Context, target *taskdir.Store, request ForwardedEstablishment, host EstablishmentHost) (*StartupAttempt, error) {
	return establishForwardedOutside(ctx, target, request, host, producerNative{})
}

func establishForwardedOutside(ctx context.Context, target *taskdir.Store, request ForwardedEstablishment, host EstablishmentHost, native producerNative) (*StartupAttempt, error) {
	if ctx == nil || target == nil || host == nil || request.Environment == nil {
		return nil, os.ErrInvalid
	}
	if err := request.Context.Validate(); err != nil {
		return nil, err
	}
	starter, err := captureOutsideProducer(ctx, request.Environment)
	if err != nil {
		return nil, err
	}
	selected, err := readForwardedContext(ctx, target, request.Context)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrForwardedStateUnreadable, err)
	}
	establishment := EstablishmentRequest{Context: selected, Initial: request.Initial, Deadline: request.Deadline}
	return establishCaptured(ctx, target, establishment, capturedEstablishment{starter: starter, prepare: host.PrepareOutsideRunner}, native)
}

func readForwardedContext(ctx context.Context, target *taskdir.Store, reference LaunchContextReference) (selected LaunchContext, resultErr error) {
	pin, err := target.PinRootContext(ctx)
	if err != nil {
		return LaunchContext{}, err
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, pin.Root(), predicate.Default())
	if err != nil {
		return LaunchContext{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	selected, err = readLaunchContext(ctx, reader, reference)
	if err != nil {
		return LaunchContext{}, err
	}
	if err = reference.ValidateContext(selected, pin.Root(), pin.RootID()); err != nil {
		return LaunchContext{}, err
	}
	return selected, nil
}
