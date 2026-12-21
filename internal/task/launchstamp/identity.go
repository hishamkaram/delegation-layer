package launchstamp

import (
	"errors"
	"fmt"
	"path/filepath"
	"unicode"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
)

// Maximum provider version text retained in terminal launch evidence. Runtime
// capability parsing remains unbounded by release policy; this separate bound
// leaves room for the rest of the bounded provider.started.json and
// provider.exit control records so a refreshed observation cannot make
// publication fail after the provider has started.
const MaxProviderRuntimeEvidenceVersionBytes = 64 * 1024

// ProviderRuntimeIdentity records the provider executable selected at the
// final launch boundary. It is separate from MetaRecord because a provider
// may be upgraded after admission and before its turn starts.
type ProviderRuntimeIdentity struct {
	Executable string
	Version    string
	SHA256     string
}

// ValidateProviderRuntimeIdentity validates an optional final-launch
// observation. Empty identities preserve compatibility with records written
// before runtime identity evidence was recorded. A nonempty identity names its
// resolved executable; the reported version and executable digest are optional
// observations, validated only when present.
func ValidateProviderRuntimeIdentity(identity ProviderRuntimeIdentity) error {
	if identity == (ProviderRuntimeIdentity{}) {
		return nil
	}
	if !filepath.IsAbs(identity.Executable) || filepath.Clean(identity.Executable) != identity.Executable {
		return errors.New("provider runtime executable must be a resolved absolute path")
	}
	if identity.Version != "" {
		if err := validateProviderRuntimeVersion(identity.Version); err != nil {
			return err
		}
	}
	if identity.SHA256 != "" {
		if err := taskdigest.ValidateSHA256(identity.SHA256); err != nil {
			return fmt.Errorf("provider runtime executable digest: %w", err)
		}
	}
	return nil
}

func validateProviderRuntimeVersion(version string) error {
	if !recordtext.Nonblank(version) {
		return errors.New("provider runtime version must not be blank")
	}
	if !utf8.ValidString(version) {
		return errors.New("provider runtime version must be valid UTF-8")
	}
	for _, character := range version {
		if unicode.IsControl(character) {
			return errors.New("provider runtime version contains control characters")
		}
	}
	return nil
}

// ValidateProviderRuntimeEvidenceIdentity applies the terminal-record bound
// after validating the provider identity itself. Capability observations keep
// accepting any valid nonempty version; only the bounded terminal evidence
// representation has this storage safeguard.
func ValidateProviderRuntimeEvidenceIdentity(identity ProviderRuntimeIdentity) error {
	if err := ValidateProviderRuntimeIdentity(identity); err != nil {
		return err
	}
	if identity.Executable != "" && len(identity.Version) > MaxProviderRuntimeEvidenceVersionBytes {
		return fmt.Errorf("%w: provider runtime version exceeds terminal evidence bound", controlrecord.ErrControlRecordTooBig)
	}
	return nil
}
