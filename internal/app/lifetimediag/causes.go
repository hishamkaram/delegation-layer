// Package lifetimediag records bounded, private diagnostics without copying raw errors.
package lifetimediag

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

// CauseLimit bounds how many concrete causes one diagnostic names.
const CauseLimit = 16

// StageReporter records a guardian write attempt's stage
// cleanup failure. A durable record can leave an orphaned stage file that
// every reader ignores, so the cause goes to the private diagnostic line and
// never changes the lifetime result; only a failed diagnostic write is kept in
// err. The
// guardian calls report from its run goroutine only.
type StageReporter struct {
	stderr io.Writer
	err    error
}

func NewStageReporter(stderr io.Writer) *StageReporter { return &StageReporter{stderr: stderr} }
func (r *StageReporter) Err() error                    { return r.err }

func (r *StageReporter) Report(cause error) {
	r.err = errors.Join(r.err, Write(r.stderr, "guardian stage cleanup", cause))
}

// Write writes one private operational line naming
// only the code-owned identities of a lifetime role's failure causes.
func Write(stderr io.Writer, role string, cause error) error {
	return log.New(stderr, "", log.LstdFlags).Output(2, Line("lifetime "+role, cause))
}

// Line is the one private operational line for a failure of
// subject: it names only code-owned cause identities, never error text.
func Line(subject string, cause error) string {
	return "delegate: " + subject + " failed: causes=" + strings.Join(lifetimeGuardianCauseIdentities(cause), ",")
}

// lifetimeGuardianCauseIdentities names every concrete cause in the error
// tree, depth first, so joined faults stay visible. A cause is named by its
// exported sentinel, its errno, or, when unknown, only its Go type.
func lifetimeGuardianCauseIdentities(cause error) []string {
	identities := make([]string, 0, CauseLimit)
	pending := []error{cause}
	omitted := 0
	for len(pending) > 0 {
		current := pending[0]
		pending = pending[1:]
		if current == nil {
			continue
		}
		if children := lifetimeGuardianCauseChildren(current); len(children) > 0 {
			// Concat copies: Unwrap may return the wrapper's own slice.
			pending = slices.Concat(children, pending)
			continue
		}
		if len(identities) == CauseLimit {
			omitted++
			continue
		}
		identities = append(identities, lifetimeGuardianLeafIdentity(current))
	}
	if omitted > 0 {
		identities = append(identities, fmt.Sprintf("omitted:%d", omitted))
	}
	return identities
}

// lifetimeGuardianCauseChildren returns the errors a node wraps; a leaf
// returns none.
func lifetimeGuardianCauseChildren(node error) []error {
	if joined, ok := node.(interface{ Unwrap() []error }); ok {
		return joined.Unwrap()
	}
	if child := errors.Unwrap(node); child != nil {
		return []error{child}
	}
	return nil
}

// lifetimeGuardianLeafIdentity names one leaf by identity, never by message.
func lifetimeGuardianLeafIdentity(leaf error) string {
	for _, sentinel := range lifetimeGuardianSentinels() {
		if errors.Is(leaf, sentinel.err) {
			return sentinel.name
		}
	}
	var errno syscall.Errno
	if errors.As(leaf, &errno) {
		return fmt.Sprintf("errno:%d", uintptr(errno))
	}
	return fmt.Sprintf("unknown:%T", leaf)
}

type lifetimeGuardianSentinel struct {
	name string
	err  error
}

// lifetimeGuardianSentinels lists the exported sentinels a guardian run can
// return, with their code names.
func lifetimeGuardianSentinels() []lifetimeGuardianSentinel {
	return []lifetimeGuardianSentinel{
		{"task.ErrEvidenceFault", task.ErrEvidenceFault},
		{"task.ErrIdentityMismatch", taskfault.ErrIdentityMismatch},
		{"task.ErrInvariantFault", task.ErrInvariantFault},
		{"task.ErrLifetimeRecordConflict", task.ErrLifetimeRecordConflict},
		{"task.ErrStageCleanup", task.ErrStageCleanup},
		{"task.ErrUncertainDurability", prooferr.ErrUncertainDurability},
		{"task.ErrLockBusy", task.ErrLockBusy},
		{"task.ErrTerminalTask", task.ErrTerminalTask},
		{"task.ErrInvalidTaskID", recordid.ErrInvalidTaskID},
		{"task.ErrInvalidRootID", recordid.ErrInvalidRootID},
		{"task.ErrUnsupportedSchema", taskfault.ErrUnsupportedSchema},
		{"task.ErrDuplicateKey", controlrecord.ErrDuplicateKey},
		{"task.ErrTrailingJSON", controlrecord.ErrTrailingJSON},
		{"task.ErrControlRecordTooBig", controlrecord.ErrControlRecordTooBig},
		{"task.ErrInvalidEnum", taskfault.ErrInvalidEnum},
		{"task.ErrLifetimeUnlaunched", lifetimerecord.ErrLifetimeUnlaunched},
		{"lifetime.ErrInvalidRef", scopeerr.ErrInvalidRef},
		{"lifetime.ErrInvalidLaunchRef", scopeerr.ErrInvalidLaunchRef},
		{"lifetime.ErrUnsupported", scopeerr.ErrUnsupported},
		{"lifetime.ErrClosed", scopeerr.ErrClosed},
		{"lifetime.ErrScopeAbsent", scopeerr.ErrScopeAbsent},
		{"lifetime.ErrScopeExists", scopeerr.ErrScopeExists},
		{"lifetime.ErrNilContext", scopeerr.ErrNilContext},
		{"lifetime.ErrNotEmpty", scopeerr.ErrNotEmpty},
		{"lifetime.ErrConflictingSysProc", scopeerr.ErrConflictingSysProc},
		{"lifetime.ErrUnverifiableLaunch", scopeerr.ErrUnverifiableLaunch},
		{"guardian.ErrProofPending", guardianclosure.ErrProofPending},
		{"guardian.ErrRecoveryPending", guardianrecovery.ErrRecoveryPending},
		{"taskdir.ErrUnsupportedFilesystem", taskdir.ErrUnsupportedFilesystem},
		{"taskdir.ErrLockOrderViolation", filelease.ErrLockOrderViolation},
		{"taskdir.ErrLockNotHeld", filelease.ErrLockNotHeld},
		{"verifiedexec.ErrAdmittedExecutableChanged", verifiedexec.ErrAdmittedExecutableChanged},
		{"context.Canceled", context.Canceled},
		{"context.DeadlineExceeded", context.DeadlineExceeded},
		{"os.ErrClosed", os.ErrClosed},
		{"io.EOF", io.EOF},
		{"io.ErrUnexpectedEOF", io.ErrUnexpectedEOF},
	}
}
