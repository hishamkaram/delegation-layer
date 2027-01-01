package command

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/config"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func NoPositional(command string, positional []string) error {
	if len(positional) != 0 {
		return fmt.Errorf("unexpected extra argument %q for %s", positional[0], command)
	}
	return nil
}

// Provider checks the --provider operand. Its text says how to find a valid
// ID; the error still matches the configuration's own.
func Provider(id string) error {
	err := config.ValidateProvider(id)
	switch {
	case err == nil:
		return nil
	case id == "":
		return &operandError{message: "no provider was selected; pass --provider with an ID that delegate providers lists", cause: err}
	}
	return &operandError{message: fmt.Sprintf("--provider %q is not a provider ID such as codex:exec; delegate providers lists the IDs", id), cause: err}
}

// SHA256 checks a digest or context token and names the flag that carried it.
func SHA256(flag, value string) error {
	if err := taskdigest.ValidateSHA256(value); err != nil {
		return fmt.Errorf("%s: %w", flag, err)
	}
	return nil
}

// ID checks an identifier and names the operand that carried it. Tasks,
// messages, workspaces, checkpoints and operations share one form of ID.
func ID(operand, value string) error {
	if err := recordid.ValidateTaskID(value); err != nil {
		return &operandError{message: fmt.Sprintf("%s %q is not a valid ID: it must be exactly 32 lowercase hex characters", operand, value), cause: err}
	}
	return nil
}

type operandError struct {
	message string
	cause   error
}

func (e *operandError) Error() string { return e.message }
func (e *operandError) Unwrap() error { return e.cause }
