// Package gitbinding checks the identity shared by source, checkout and registration records.
package gitbinding

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
)

const (
	SourceName       = "source.json"
	CheckoutName     = "checkout.json"
	RegistrationName = "registration.json"
)

func EmbeddedMatches(source gitrepocontract.Source, checkout gitrepocontract.Checkout) bool {
	return checkout.Source == source
}

func MatchSource(record registrationcontract.Registration, source gitrepocontract.Source) error {
	if record.SourceRoot != source.Root || record.CommonDir != source.CommonDir || record.GitDir != source.GitDir || record.RelativeCwd != source.RelativeCwd || record.BaseOID != source.BaseOID || record.ObjectFormat != source.ObjectFormat || record.SourceChangesExcluded != source.Dirty {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func MatchCheckout(record registrationcontract.Registration, checkout gitrepocontract.Checkout) error {
	if record.AdminDir != checkout.AdminDir || record.AdminBacklink != checkout.AdminBacklink || record.CheckoutPath != checkout.CheckoutPath || record.CanonicalCwd != checkout.Workdir {
		return taskfault.ErrIdentityMismatch
	}
	return MatchSource(record, checkout.Source)
}

func ValidateSource(source gitrepocontract.Source) error {
	if err := gitrepocontract.ValidateSourceShape(source); err != nil {
		return err
	}
	if _, recorded := source.CommonDirIdentity(); !recorded && source.CommonDirDevice != 0 {
		return errors.Join(gitrepocontract.ErrInvalidGitContext, taskfault.ErrIdentityMismatch)
	}
	for _, path := range []string{source.Root, source.CommonDir, source.GitDir} {
		if err := locationcontract.ValidateAbsoluteCleanPath(path); err != nil {
			return errors.Join(gitrepocontract.ErrInvalidGitContext, err)
		}
	}
	return nil
}

func ValidateCheckout(checkout gitrepocontract.Checkout) error {
	if err := ValidateSource(checkout.Source); err != nil {
		return err
	}
	for _, path := range []string{checkout.CheckoutPath, checkout.Workdir, checkout.AdminDir, checkout.AdminBacklink} {
		if err := locationcontract.ValidateAbsoluteCleanPath(path); err != nil {
			return errors.Join(gitrepocontract.ErrIdentityMismatch, err)
		}
	}
	if checkout.AdminDir != checkout.AdminBacklink || !locationcontract.PathWithin(checkout.CheckoutPath, checkout.Workdir) {
		return gitrepocontract.ErrIdentityMismatch
	}
	relative := filepath.FromSlash(checkout.Source.RelativeCwd)
	expectedWorkdir := filepath.Join(checkout.CheckoutPath, relative)
	if filepath.Clean(expectedWorkdir) != checkout.Workdir {
		return fmt.Errorf("%w: checkout workdir does not match source relative cwd", gitrepocontract.ErrIdentityMismatch)
	}
	return nil
}

func ValidateRegistration(record registrationcontract.Registration, workspaceID string) error {
	if record.SchemaVersion != task.SchemaVersion || record.WorkspaceID != workspaceID {
		return taskfault.ErrIdentityMismatch
	}
	if err := recordid.ValidateTaskID(record.WorkspaceID); err != nil {
		return err
	}
	if err := validateRegistrationPaths(record); err != nil {
		return err
	}
	if err := validateRegistrationGit(record); err != nil {
		return err
	}
	return validateRegistrationCoordinates(record)
}

func validateRegistrationPaths(record registrationcontract.Registration) error {
	for _, path := range []string{record.SourceRoot, record.CommonDir, record.GitDir, record.AdminDir, record.AdminBacklink, record.CheckoutPath, record.CanonicalCwd} {
		if err := locationcontract.ValidateAbsoluteCleanPath(path); err != nil {
			return err
		}
	}
	return gitrepocontract.ValidateSourceRelativeCwd(record.RelativeCwd)
}

func validateRegistrationGit(record registrationcontract.Registration) error {
	if err := gitobject.ValidateObjectFormat(record.ObjectFormat); err != nil {
		return err
	}
	if err := gitobject.ValidateOID(record.BaseOID, record.ObjectFormat); err != nil {
		return err
	}
	if record.BaseRef == "" {
		return nil
	}
	return gitrepocontract.ValidateRevision(record.BaseRef)
}

func validateRegistrationCoordinates(record registrationcontract.Registration) error {
	if record.AdminDir != record.AdminBacklink || !locationcontract.PathWithin(record.CheckoutPath, record.CanonicalCwd) {
		return taskfault.ErrIdentityMismatch
	}
	expectedCwd := filepath.Join(record.CheckoutPath, filepath.FromSlash(record.RelativeCwd))
	if filepath.Clean(expectedCwd) != record.CanonicalCwd {
		return taskfault.ErrIdentityMismatch
	}
	if record.ContainerIdentity.Device == 0 || record.ContainerIdentity.Inode == 0 || record.CheckoutIdentity.Device == 0 || record.CheckoutIdentity.Inode == 0 {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// MatchBase binds a turn baseline or capture to its canonical Git source.
func MatchBase(baseOID, objectFormat string, source gitrepocontract.Source) error {
	if baseOID != source.BaseOID || objectFormat != source.ObjectFormat {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
