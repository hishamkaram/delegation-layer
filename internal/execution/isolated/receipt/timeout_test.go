package receipt

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func TestNativeTimeoutClassificationRequiresProvenCompletion(t *testing.T) {
	proven := RecordedError(Result{ExitCode: -1, Expired: true})
	if !TimedOut(proven) || !errors.Is(proven, context.DeadlineExceeded) {
		t.Fatalf("proven timeout lost: %v", proven)
	}
	for _, err := range []error{context.DeadlineExceeded, errors.Join(proven, io.EOF), errors.Join(proven, context.Canceled), RecordedError(Result{ExitCode: -1, Expired: true, Fault: "bounded helper fault"})} {
		if TimedOut(err) {
			t.Fatalf("uncertain completion became timeout: %v", err)
		}
	}
}

func TestNativeTimeoutIncludesConfirmedCallbackNonzeroExit(t *testing.T) {
	expired := RecordedError(Result{Exited: true, ExitCode: 1, Expired: true})
	if !TimedOut(expired) {
		t.Fatal("known expiry with callback nonzero exit became uncertain")
	}
	if TimedOut(errors.Join(expired, io.EOF)) {
		t.Fatal("callback expiry hid joined transport fault")
	}
}

func TestNativeCommandNaturalExitIsSeparateFromCleanupAndCancellation(t *testing.T) {
	clean := RecordedError(Result{ExitCode: 128, Exited: true})
	var exit interface{ ExitCode() int }
	if !errors.As(clean, &exit) || exit.ExitCode() != 128 {
		t.Fatalf("natural exit lost: %v", clean)
	}
	mixed := RecordedError(Result{ExitCode: 128, Exited: true, Fault: "cleanup failed", Canceled: true})
	leaves := 0
	pure := prooferr.AllErrorCauses(mixed, func(cause error) bool { leaves++; var code interface{ ExitCode() int }; return errors.As(cause, &code) })
	if pure || leaves == 0 || !errors.Is(mixed, context.Canceled) {
		t.Fatalf("cleanup/cancellation hidden behind exit: %v", mixed)
	}
	if err := RecordedError(Result{}); err == nil {
		t.Fatal("empty completion accepted as success")
	}
}
