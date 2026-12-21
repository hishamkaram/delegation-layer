package supervisorref

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
)

// ValidateSupervisorRef checks persisted supervisor coordinates and provenance.
func ValidateSupervisorRef(ref SupervisorRef) error {
	if err := ref.ExecutableIdentity.Validate(); err != nil {
		return err
	}
	if ref.ExecutableIdentity == execidentity.ExecutableIdentityInstalledPathV1 {
		if err := validateInstalledSupervisorRef(ref); err != nil {
			return err
		}
	}
	for _, executable := range []struct {
		name  string
		value string
	}{
		{name: "client", value: ref.ClientExecutable},
		{name: "daemon", value: ref.DaemonExecutable},
	} {
		if err := validateOptionalSupervisorExecutable(executable.name, executable.value); err != nil {
			return err
		}
	}
	for _, digest := range []string{ref.ClientSHA256, ref.DaemonSHA256, ref.ResolvedConfigSHA256} {
		if digest != "" {
			if err := taskdigest.ValidateSHA256(digest); err != nil {
				return err
			}
		}
	}
	if err := validateSupervisorResolution(ref); err != nil {
		return err
	}
	if !filepath.IsAbs(ref.ConfigPath) || filepath.Clean(ref.ConfigPath) != ref.ConfigPath {
		return errors.New("supervisor config path must be canonical and absolute")
	}
	if !recordtext.Nonblank(ref.Endpoint) || !recordtext.Nonblank(ref.ObservedVersion) {
		return errors.New("missing supervisor endpoint or version")
	}
	return taskdigest.ValidateSHA256(ref.ConfigDigest)
}

func validateInstalledSupervisorRef(ref SupervisorRef) error {
	if ref.ClientSHA256 != "" || ref.DaemonSHA256 != "" {
		return errors.New("installed supervisor identity contains executable digests")
	}
	if ref.ClientExecutable == "" {
		return errors.New("missing saved supervisor client executable")
	}
	return taskdigest.ValidateSHA256(ref.ResolvedConfigSHA256)
}

func validateSupervisorResolution(ref SupervisorRef) error {
	if ref.ResolutionOS == "" {
		return validateLegacySupervisorResolution(ref)
	}
	if ref.ResolutionOS != "linux" && ref.ResolutionOS != "darwin" {
		return errors.New("supervisor resolution has an unsupported operating system")
	}
	if err := validateRequiredResolutionPaths(ref); err != nil {
		return err
	}
	if err := validateResolutionPathOptional("working directory", ref.ResolutionCwd); err != nil {
		return err
	}
	if err := validateResolutionPathOptional("runtime directory", ref.ResolutionRuntime); err != nil {
		return err
	}
	if ref.ResolutionUsername == "" || strings.ContainsAny(ref.ResolutionUsername, "/\\\x00") {
		return errors.New("supervisor resolution username is invalid")
	}
	return nil
}

func validateLegacySupervisorResolution(ref SupervisorRef) error {
	if ref.ResolutionHome != "" || ref.ResolutionDataLocal != "" || ref.ResolutionConfig != "" || ref.ResolutionRuntime != "" || ref.ResolutionUsername != "" {
		return errors.New("supervisor resolution is incomplete")
	}
	return validateResolutionPathOptional("working directory", ref.ResolutionCwd)
}

func validateRequiredResolutionPaths(ref SupervisorRef) error {
	for _, path := range []struct {
		name  string
		value string
	}{
		{"home", ref.ResolutionHome},
		{"data directory", ref.ResolutionDataLocal},
		{"config directory", ref.ResolutionConfig},
	} {
		if err := validateResolutionPath(path.name, path.value); err != nil {
			return err
		}
	}
	return nil
}

func validateResolutionPathOptional(name, value string) error {
	if value == "" {
		return nil
	}
	return validateResolutionPath(name, value)
}

func validateResolutionPath(name, value string) error {
	if !filepath.IsAbs(value) || filepath.Clean(value) != value || strings.ContainsRune(value, '\x00') {
		return fmt.Errorf("supervisor resolution %s must be a clean absolute path", name)
	}
	return nil
}

func validateOptionalSupervisorExecutable(name, value string) error {
	if value == "" {
		return nil
	}
	if !recordtext.Nonblank(value) || !filepath.IsAbs(value) || filepath.Clean(value) != value {
		return fmt.Errorf("supervisor %s must be a clean absolute path", name)
	}
	return nil
}

// ValidateFreshSupervisorRef requires a complete binding without reading files.
// Unmarked records retain their historical digest requirements.
func ValidateFreshSupervisorRef(ref SupervisorRef) error {
	if err := ValidateSupervisorRef(ref); err != nil {
		return err
	}
	if ref.ExecutableIdentity == execidentity.ExecutableIdentityInstalledPathV1 {
		return nil
	}
	if ref.ClientExecutable == "" {
		return errors.New("missing saved supervisor client executable")
	}
	if err := taskdigest.ValidateSHA256(ref.ClientSHA256); err != nil {
		return err
	}
	return taskdigest.ValidateSHA256(ref.ResolvedConfigSHA256)
}
