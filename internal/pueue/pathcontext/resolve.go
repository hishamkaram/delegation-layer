package pathcontext

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Resolve(environment []string, supplied *Context, pinned bool) (Context, error) {
	if pinned {
		if supplied == nil {
			return Context{}, protocol.ErrConfiguration
		}
		resolution := *supplied
		if err := Validate(resolution); err != nil {
			return Context{}, err
		}
		return resolution, nil
	}
	return resolveEnvironment(environment, supplied, "command")
}

// ResolvePrivate resolves a supervisor environment after its caller has honored any pinned selection.
func ResolvePrivate(environment []string, supplied *Context) (Context, error) {
	return resolveEnvironment(environment, supplied, "private supervisor")
}

func resolveEnvironment(environment []string, supplied *Context, role string) (Context, error) {
	current, err := FromEnvironment(environment)
	if err != nil {
		return Context{}, err
	}
	if supplied == nil {
		return current, nil
	}
	resolution := *supplied
	if err := Validate(resolution); err != nil {
		return Context{}, err
	}
	if !Same(resolution, current) {
		return Context{}, fmt.Errorf("%w: resolution does not match %s environment", protocol.ErrConfiguration, role)
	}
	return resolution, nil
}
