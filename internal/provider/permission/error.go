package permission

import (
	"errors"
	"fmt"
	"slices"

	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

// ErrUnsupportedOption identifies a request option not supported by the
// selected provider.
var ErrUnsupportedOption = errors.New("unsupported provider option")

var (
	ErrUnsupportedPermission    = errors.New("unsupported_permission")
	ErrUnsupportedCwdEncoding   = errors.New("unsupported_cwd_encoding")
	ErrUnsupportedBriefEncoding = errors.New("unsupported_brief_encoding")
)

// UnsupportedPermissionError reports an unsupported request before any provider
// preparation. Supported contains catalog modes, never a silent fallback.
type UnsupportedPermissionError struct {
	Provider  string   `json:"provider"`
	Requested string   `json:"requested"`
	Supported []string `json:"supported"`
}

func (e *UnsupportedPermissionError) Error() string {
	return fmt.Sprintf("unsupported_permission: %s does not support %s; submit an explicit supported permission", e.Provider, e.Requested)
}

func (e *UnsupportedPermissionError) Is(target error) bool {
	return target == ErrUnsupportedPermission || target == providercontract.ErrProfileUnavailable
}

func unsupportedPermission(provider, requested string, supported []string) error {
	return &UnsupportedPermissionError{Provider: provider, Requested: requested, Supported: slices.Clone(supported)}
}
