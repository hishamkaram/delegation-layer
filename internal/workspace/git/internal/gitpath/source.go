package gitpath

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
)

func ValidateSource(source gitrepo.Source) error {
	if err := gitrepo.ValidateSourceShape(source); err != nil {
		return err
	}
	return validateSourceDirectories(source)
}

func validateSourceDirectories(source gitrepo.Source) error {
	if _, err := Directory(source.Root); err != nil {
		return fmt.Errorf("validate Git root: %w", err)
	}
	if _, err := Directory(source.CommonDir); err != nil {
		return fmt.Errorf("validate Git common dir: %w", err)
	}
	if _, err := Directory(source.GitDir); err != nil {
		return fmt.Errorf("validate Git dir: %w", err)
	}
	return nil
}
