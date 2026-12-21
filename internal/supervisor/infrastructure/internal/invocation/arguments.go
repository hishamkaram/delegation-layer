package invocation

import (
	"strconv"
	"strings"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

const ownerModeArgument = "--infrastructure-owner"

// Invocation is routing/reference data only, never native birth or Start
// authority. Parsing performs no environment, filesystem, descriptor or process I/O.
type Invocation struct {
	Root    string
	RootID  string
	Startup infrastartup.StartupReference
}

func (i Invocation) validate() error {
	if _, err := infraorigin.NewOrigin(i.Root, i.RootID); err != nil {
		return err
	}
	return i.Startup.Validate()
}

// Recognition runs before validation so malformed or misplaced owner modes can
// never fall through to another runner mode.
func Parse(args []string) (Invocation, bool, error) {
	handled := false
	for _, argument := range args {
		if argument == ownerModeArgument || strings.HasPrefix(argument, ownerModeArgument+"=") {
			handled = true
			break
		}
	}
	if !handled {
		return Invocation{}, false, nil
	}
	if len(args) != 11 || args[0] != ownerModeArgument {
		return Invocation{}, true, infraorigin.ErrIdentity
	}
	invocation, err := parseOwnerValues(args[1:])
	if err != nil {
		return Invocation{}, true, err
	}
	if err = invocation.validate(); err != nil {
		return Invocation{}, true, err
	}
	return invocation, true, nil
}

func parseOwnerValues(args []string) (Invocation, error) {
	var invocation Invocation
	seen := make(map[string]bool, 5)
	for index := 0; index < len(args); index += 2 {
		key, value := args[index], args[index+1]
		if seen[key] || value == "" || strings.HasPrefix(value, "-") {
			return Invocation{}, infraorigin.ErrIdentity
		}
		seen[key] = true
		switch key {
		case "--root":
			invocation.Root = value
		case "--root-id":
			invocation.RootID = value
		case "--sequence":
			sequence, err := strconv.ParseUint(value, 10, 64)
			if err != nil || strconv.FormatUint(sequence, 10) != value {
				return Invocation{}, infraorigin.ErrIdentity
			}
			invocation.Startup.Sequence = sequence
		case "--epoch":
			invocation.Startup.Epoch = value
		case "--intent-sha256":
			invocation.Startup.IntentSHA256 = value
		default:
			return Invocation{}, infraorigin.ErrIdentity
		}
	}
	return invocation, nil
}

// Arguments is the sole canonical argv encoder for this private mode.
func Arguments(root, rootID string, reference infrastartup.StartupReference) ([]string, error) {
	invocation := Invocation{Root: root, RootID: rootID, Startup: reference}
	if err := invocation.validate(); err != nil {
		return nil, err
	}
	return []string{ownerModeArgument, "--root", root, "--root-id", rootID, "--sequence", strconv.FormatUint(reference.Sequence, 10), "--epoch", reference.Epoch, "--intent-sha256", reference.IntentSHA256}, nil
}
