package refproof

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
)

const (
	refAbsenceProvenStdout      = "start: ok\nprepare: ok\nabort: ok\n"
	refAbsenceUnsupportedStdout = "start: ok\n"
	// update-ref dies with an untranslated "unknown command: %s" body for the
	// first record it cannot parse; LC_ALL=C pins the localized prefix.
	refAbsenceUnsupportedStderrPrefix = "fatal: unknown command: symref-verify "

	// The native control repository's names: an absent name native Git must
	// accept, and a dangling symbolic ref it must refuse.
	AbsentRef   = "refs/delegate/control/absent"
	DanglingRef = "refs/delegate/control/dangling"
	TargetRef   = "refs/delegate/control/missing"
	// Native Git 2.52.0 and later refuse symref-verify of a dangling
	// symbolic ref with exactly this exit, acknowledgement and diagnostic,
	// under LC_ALL=C, naming the refused ref.
	danglingRefusedStdout       = "start: ok\n"
	danglingRefusedStderrPrefix = "fatal: prepare: cannot lock ref '"
	danglingRefusedStderrSuffix = "': dangling symref already exists\n"
)

var (
	ErrUnsupported                = errors.New("native Git update-ref does not support symref-verify")
	errUnexpectedRefAbsenceOutput = errors.New("native Git ref absence verification reported unexpected output")

	ErrBulkUnprovable = errors.New("bulk ref absence is not provable: native Git did not refuse a dangling symbolic ref")
)

func Batch(refs []string) []byte {
	batch := make([]byte, 0, len(refs)*80+32)
	batch = append(batch, "start\x00"...)
	for _, ref := range refs {
		batch = append(batch, "symref-verify "...)
		batch = append(batch, ref...)
		batch = append(batch, 0, 0)
	}
	return append(batch, "prepare\x00abort\x00"...)
}

// Classify decides one verify-only batch. Success needs a clean
// exit, the exact acknowledgements, and no diagnostic. Unsupported needs one
// ordinary fatal exit as the only cause and the exact unknown-command line for
// the submitted first name; every other result is unreadable with its cause.
func Classify(stdout, stderr []byte, runErr error, firstRef string) error {
	if runErr == nil {
		if string(stdout) == refAbsenceProvenStdout && len(stderr) == 0 {
			return nil
		}
		return errors.Join(ownedref.ErrRefUnreadable, gitresult.WithStderr(errUnexpectedRefAbsenceOutput, stderr))
	}
	if gitresult.ExitedOnlyWith(runErr, gitresult.FatalExit) &&
		string(stdout) == refAbsenceUnsupportedStdout &&
		string(stderr) == refAbsenceUnsupportedStderrPrefix+firstRef+"\n" {
		return ErrUnsupported
	}
	return errors.Join(ownedref.ErrRefUnreadable, fmt.Errorf("verify missing Git refs are absent: %w", gitresult.WithStderr(runErr, stderr)))
}

// ClassifyOwned keeps Classify's verdict and
// cause. Only native Git's exact dangling-symref refusal of a submitted name
// adds ownedref.ErrHiddenOwnedRef; any other failure keeps its classification.
func ClassifyOwned(stdout, stderr []byte, runErr error, refs []string) error {
	err := Classify(stdout, stderr, runErr, refs[0])
	if ref, refused := nativeDanglingRefusal(stdout, stderr, runErr, refs); refused {
		return errors.Join(err, fmt.Errorf("%w: native Git refused %q as a dangling symbolic ref", ownedref.ErrHiddenOwnedRef, ref))
	}
	return err
}

// nativeDanglingRefusal reports the submitted ref native Git refused as a
// dangling symbolic ref: one ordinary fatal exit as the only cause, the start
// acknowledgement alone, and exactly the dangling-symref diagnostic naming a
// member of refs. Any other result is not this refusal.
func nativeDanglingRefusal(stdout, stderr []byte, runErr error, refs []string) (string, bool) {
	if runErr == nil || !gitresult.ExitedOnlyWith(runErr, gitresult.FatalExit) || string(stdout) != danglingRefusedStdout {
		return "", false
	}
	named, found := strings.CutPrefix(string(stderr), danglingRefusedStderrPrefix)
	if !found {
		return "", false
	}
	ref, found := strings.CutSuffix(named, danglingRefusedStderrSuffix)
	if !found || !slices.Contains(refs, ref) {
		return "", false
	}
	return ref, true
}

// ClassifyControl accepts only native Git's exact refusal of the
// dangling control ref: one ordinary fatal exit, the start acknowledgement,
// and the dangling-symref diagnostic. It reports accepted only for a clean
// exit with the exact proven acknowledgements and no diagnostic: the one
// result that shows this Git treats a dangling symbolic ref as absent. Any
// other result is a fault of the control itself.
func ClassifyControl(stdout, stderr []byte, runErr error) (accepted bool, err error) {
	if _, refused := nativeDanglingRefusal(stdout, stderr, runErr, []string{DanglingRef}); refused {
		return false, nil
	}
	switch {
	case runErr == nil && string(stdout) == refAbsenceProvenStdout && len(stderr) == 0:
		return true, errors.Join(ownedref.ErrRefUnreadable, ErrBulkUnprovable)
	case runErr == nil:
		return false, errors.Join(ownedref.ErrRefUnreadable, ErrBulkUnprovable, gitresult.WithStderr(errUnexpectedRefAbsenceOutput, stderr))
	default:
		return false, errors.Join(ownedref.ErrRefUnreadable, ErrBulkUnprovable, fmt.Errorf("native dangling control: %w", gitresult.WithStderr(runErr, stderr)))
	}
}
