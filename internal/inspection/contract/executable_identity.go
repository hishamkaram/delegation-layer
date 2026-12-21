package contract

import (
	"errors"
	"fmt"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
)

func validateBindingExecutableIdentity(binding Binding) error {
	if err := binding.ExecutableIdentity.Validate(); err != nil {
		return fmt.Errorf("inspection executable identity: %w", err)
	}
	if binding.ExecutableIdentity == execidentity.ExecutableIdentityInstalledPathV1 && (binding.HelperSHA256 != "" || binding.WorkerSHA256 != "") {
		return errors.New("installed inspection identity contains executable digests")
	}
	return nil
}

func validateBindingExecutables(binding Binding) error {
	if err := validateBindingExecutableIdentity(binding); err != nil {
		return err
	}
	for name, value := range map[string]string{"inspection helper executable": binding.HelperExecutable, "inspection worker executable": binding.WorkerExecutable} {
		if err := validateAbsoluteCleanPath(name, value); err != nil {
			return err
		}
	}
	if binding.ExecutableIdentity == execidentity.ExecutableIdentityInstalledPathV1 {
		return nil
	}
	if binding.HelperSHA256 != "" {
		if err := taskdigest.ValidateSHA256(binding.HelperSHA256); err != nil {
			return fmt.Errorf("inspection helper digest: %w", err)
		}
	}
	if err := taskdigest.ValidateSHA256(binding.WorkerSHA256); err != nil {
		return fmt.Errorf("inspection worker digest: %w", err)
	}
	return nil
}
