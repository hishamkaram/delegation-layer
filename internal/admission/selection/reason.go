package selection

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// refusals explains why no provider was picked.
type refusals struct {
	supportedModes []string
	reasons        []string
	// beyondAuthentication means a provider was refused for another cause.
	beyondAuthentication bool
	// defaulted is the first refusal that --interactive=false would lift.
	defaulted *interactionmode.DefaultRefusedError
}

func (r *refusals) add(provider string, err error) {
	if !errors.Is(err, providercontract.ErrAuthenticationBlocked) {
		r.beyondAuthentication = true
	}
	var defaulted *interactionmode.DefaultRefusedError
	if r.defaulted == nil && errors.As(err, &defaulted) {
		r.defaulted = defaulted
	}
	r.reasons = append(r.reasons, boundedSelectionReason(provider, err))
}

// err prefers the refusal its caller can correct over providers that are only
// missing or not ready on this host.
func (r *refusals) err(permission string) error {
	switch {
	case r.defaulted != nil:
		return r.defaulted
	case len(r.reasons) == 0:
		slices.Sort(r.supportedModes)
		return errors.Join(ErrNoReadyProvider, &providerpermission.UnsupportedPermissionError{Provider: "auto", Requested: permission, Supported: slices.Compact(r.supportedModes)})
	case !r.beyondAuthentication:
		return prooferr.WithClass(providercontract.ErrAuthenticationBlocked, fmt.Errorf("%w: %s", ErrNoReadyProvider, strings.Join(r.reasons, "; ")))
	default:
		return fmt.Errorf("%w: %s", ErrNoReadyProvider, strings.Join(r.reasons, "; "))
	}
}

func boundedSelectionReason(provider string, err error) string {
	if err == nil {
		return provider + ": unavailable"
	}
	message := err.Error()
	if len(message) > 240 {
		message = message[:240] + "..."
	}
	return provider + ": " + message
}
