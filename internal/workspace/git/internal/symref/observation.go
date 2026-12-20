package symref

import (
	"errors"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
)

// gitSymbolicRefNotSymbolicExit is the clean status native symbolic-ref
// --quiet reports for a name that is not a symbolic ref: an absent, direct, or
// packed ref, or a detached HEAD. It never establishes absence by itself.
const gitSymbolicRefNotSymbolicExit = 1

var (
	ErrUnexpectedOutput = errors.New("git symbolic-ref reported a non-symbolic name with unexpected output")
	ErrMalformedTarget  = errors.New("git symbolic-ref reported a malformed symbolic target")
)

// Observation is what one native symbolic-ref query proves about
// one name. A symbolic name may be live or dangling; its target need not be
// owned by Delegate.
type Observation struct {
	Symbolic bool
	Target   string
}

// Classify decides a native symbolic-ref --quiet result. Exit zero
// names a symbolic target; one clean not-symbolic exit with empty streams
// means not symbolic; every other result is an operational error that keeps
// its cause.
func Classify(stdout, stderr []byte, runErr error) (Observation, error) {
	if runErr != nil {
		if !gitresult.ExitedOnlyWith(runErr, gitSymbolicRefNotSymbolicExit) {
			return Observation{}, gitresult.WithStderr(runErr, stderr)
		}
		if len(stdout) != 0 || len(stderr) != 0 {
			return Observation{}, gitresult.WithStderr(errors.Join(ErrUnexpectedOutput, runErr), stderr)
		}
		return Observation{}, nil
	}
	target := gitresult.TrimNewline(string(stdout))
	if target == "" || strings.ContainsAny(target, "\x00\n") || len(stderr) != 0 {
		return Observation{}, gitresult.WithStderr(ErrMalformedTarget, stderr)
	}
	return Observation{Symbolic: true, Target: target}, nil
}
