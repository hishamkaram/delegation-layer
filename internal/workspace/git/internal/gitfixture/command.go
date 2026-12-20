package gitfixture

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os/exec"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
)

type ExitError int

func (e ExitError) Error() string { return "git test command failed" }

func (e ExitError) ExitCode() int { return int(e) }

func CountEntry(environment []string, entry string) int {
	count := 0
	for _, candidate := range environment {
		if candidate == entry {
			count++
		}
	}
	return count
}

// IsOwnedSymbolicRefQuery matches the exact single-name owned-ref observation.
func IsOwnedSymbolicRefQuery(args []string) bool {
	return len(args) == 4 && slices.Equal(args[:3], []string{"symbolic-ref", "--quiet", "--no-recurse"}) && ownedref.ValidateOwnedRef(args[3]) == nil
}

func WriteOutput(command *exec.Cmd, data string) error {
	_, err := io.WriteString(command.Stdout, data)
	return err
}

func ContainsArgs(commands []*exec.Cmd, want []string) bool {
	for _, command := range commands {
		if slices.Equal(command.Args[3:], want) {
			return true
		}
	}
	return false
}

func WriteStreams(command *exec.Cmd, stdout, stderr string, runErr error) error {
	if err := WriteOutput(command, stdout); err != nil {
		return err
	}
	if _, err := command.Stderr.Write([]byte(stderr)); err != nil {
		return err
	}
	return runErr
}

func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
