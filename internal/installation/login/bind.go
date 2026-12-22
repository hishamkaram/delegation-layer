package login

import (
	"context"
	"errors"
	"runtime"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/installation/login/internal/session"
)

type (
	ownerKey struct{}
	owner    struct {
		id   string
		stop context.CancelFunc
		done chan struct{}
		err  error
	}
)

// Bind runs a recovered manual host in this process. There is no detached
// child and loss of logind evidence cancels the ordinary service lifecycle.
func Bind(ctx context.Context, runner, identity string, run func(context.Context) error) error {
	if runtime.GOOS != "linux" {
		return errors.ErrUnsupported
	}
	present, err := session.Present(ctx, runner, identity)
	if err != nil || !present {
		return errors.Join(session.ErrUnavailable, err)
	}
	return bound(ctx, identity, func(watch context.Context) error {
		return monitor(watch, runner, identity)
	}, run)
}

var errSessionLost = errors.New("bound login session no longer verified")

// SessionLost distinguishes the login owner's cancellation from a normal
// command shutdown. A monitor fault remains visible to the owner of Bind.
func SessionLost(ctx context.Context) bool {
	return errors.Is(context.Cause(ctx), errSessionLost)
}

func bound(ctx context.Context, identity string, observe, run func(context.Context) error) error {
	lifetime, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	watch, stop := context.WithCancel(lifetime)
	o := &owner{id: identity, stop: stop, done: make(chan struct{})}
	go func() {
		defer close(o.done)
		o.err = observe(watch)
		if watch.Err() == nil {
			cancel(errSessionLost)
		}
	}()
	err := run(context.WithValue(lifetime, ownerKey{}, o))
	return errors.Join(err, o.join())
}

func monitor(ctx context.Context, runner, identity string) error {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			present, err := session.Present(ctx, runner, identity)
			if ctx.Err() != nil {
				return nil
			}
			if err != nil || !present {
				return err
			}
		}
	}
}

func (o *owner) join() error {
	o.stop()
	<-o.done
	return o.err
}

// Reentry drains any in-flight logind probe before exec and carries the same
// binding through future upgrades. A host outside recovery keeps its own argv.
func Reentry(ctx context.Context, args []string) ([]string, error) {
	o, ok := ctx.Value(ownerKey{}).(*owner)
	if !ok {
		return args, ctx.Err()
	}
	if err := errors.Join(o.join(), ctx.Err()); err != nil {
		return nil, err
	}
	return session.Arguments(o.id, args), nil
}
